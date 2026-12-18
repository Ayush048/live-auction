package realtime

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"liveauction/internal/metrics"
)

// Event is a domain change that subscribers care about.
//
// Events are published only after the transaction that produced them has committed.
// Publishing from inside a transaction would announce a bid that a rollback then erases.
type Event struct {
	AuctionID string
	Seq       int64
	Type      ServerMessageType
	Payload   any

	// PublishedAt is stamped when the event is created, so transports can report how
	// long it took to reach a client rather than how long they took to write it.
	PublishedAt time.Time
}

// Bus fans domain events out to connected clients.
//
// The interface deliberately says nothing about transports or about Redis, so that
// Phase 7 can swap the in-process implementation for pub/sub without the SSE broker or
// the WebSocket hub noticing.
type Bus interface {
	// Publish delivers an event to every current subscriber. It never blocks.
	Publish(ctx context.Context, event Event)

	// Subscribe returns a channel of events for the given auctions and a function that
	// unsubscribes. The cleanup function must be called exactly once, and callers
	// should defer it: a leaked subscription is a leaked goroutine and a leaked channel.
	Subscribe(auctionIDs ...string) (<-chan Event, func())
}

// subscriberBuffer is how far a client may fall behind before its events are dropped.
const subscriberBuffer = 32

// MemoryBus is an in-process Bus. It is correct only within a single backend instance,
// which is what the deployment plan assumes until Redis arrives in Phase 7.
type MemoryBus struct {
	mu      sync.RWMutex
	rooms   map[string]map[chan Event]struct{}
	dropped atomic.Int64
}

// NewMemoryBus builds an empty bus.
func NewMemoryBus() *MemoryBus {
	return &MemoryBus{rooms: make(map[string]map[chan Event]struct{})}
}

// Publish sends an event to every subscriber of the auction.
//
// A subscriber whose buffer is full is skipped rather than waited on. Blocking here
// would let one client on bad wifi stall delivery for everybody else. The dropped event
// is not lost to the client: it will see a gap in `seq` and ask for a fresh snapshot.
func (b *MemoryBus) Publish(_ context.Context, event Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	for ch := range b.rooms[event.AuctionID] {
		select {
		case ch <- event:
		default:
			b.dropped.Add(1)
			metrics.DroppedEventsTotal.Inc()
		}
	}
}

// Subscribe registers one channel across any number of auctions.
//
// One channel rather than one per auction means the catalogue page needs a single
// connection for all of its cards instead of one per card.
func (b *MemoryBus) Subscribe(auctionIDs ...string) (<-chan Event, func()) {
	ch := make(chan Event, subscriberBuffer)

	b.mu.Lock()
	for _, id := range auctionIDs {
		room, ok := b.rooms[id]
		if !ok {
			room = make(map[chan Event]struct{})
			b.rooms[id] = room
		}
		room[ch] = struct{}{}
	}
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			for _, id := range auctionIDs {
				room := b.rooms[id]
				delete(room, ch)
				// Rooms are deleted when empty so the map cannot grow without bound.
				if len(room) == 0 {
					delete(b.rooms, id)
				}
			}
			// Safe to close under the write lock: Publish holds the read lock while
			// sending, so the two can never overlap.
			close(ch)
		})
	}
}

// Dropped is the number of events skipped because a subscriber could not keep up.
func (b *MemoryBus) Dropped() int64 { return b.dropped.Load() }

// Subscribers reports how many channels are registered, for leak checks in tests.
func (b *MemoryBus) Subscribers() int {
	b.mu.RLock()
	defer b.mu.RUnlock()

	unique := make(map[chan Event]struct{})
	for _, room := range b.rooms {
		for ch := range room {
			unique[ch] = struct{}{}
		}
	}
	return len(unique)
}
