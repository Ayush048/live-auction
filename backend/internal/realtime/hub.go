package realtime

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"liveauction/internal/metrics"
)

// Hub routes events to connected WebSocket clients.
//
// One goroutine owns every map in this struct. Registration, subscription and delivery
// are all messages on channels rather than direct map writes, which is why there is no
// mutex anywhere in here: the maps are only ever touched from Run.
type Hub struct {
	register    chan *Client
	unregister  chan *Client
	subscribe   chan membership
	unsubscribe chan membership
	broadcast   chan roomEvent
	targeted    chan userEvent
	inspect     chan func(*hubState)

	log     *slog.Logger
	dropped atomic.Int64
}

// hubState is the data owned by the Run goroutine.
type hubState struct {
	rooms  map[string]map[*Client]struct{}
	byUser map[string]map[*Client]struct{}
}

type membership struct {
	client    *Client
	auctionID string
}

type userEvent struct {
	userID string
	event  Event
}

// roomEvent is a broadcast, optionally skipping the client that caused it.
//
// The bidder gets a personalised copy carrying their idempotency key, so sending them
// the room copy as well would deliver the same sequence number twice.
type roomEvent struct {
	event Event
	skip  *Client
}

// NewHub builds a hub. Call Run to start it.
func NewHub(log *slog.Logger) *Hub {
	return &Hub{
		register:    make(chan *Client),
		unregister:  make(chan *Client),
		subscribe:   make(chan membership),
		unsubscribe: make(chan membership),
		broadcast:   make(chan roomEvent, 64),
		targeted:    make(chan userEvent, 64),
		inspect:     make(chan func(*hubState)),
		log:         log,
	}
}

// Run owns the hub's state until ctx is cancelled. It is the only writer of rooms and
// byUser, and must be started exactly once.
func (h *Hub) Run(ctx context.Context) {
	state := &hubState{
		rooms:  make(map[string]map[*Client]struct{}),
		byUser: make(map[string]map[*Client]struct{}),
	}

	for {
		select {
		case <-ctx.Done():
			for _, clients := range state.byUser {
				for client := range clients {
					client.close()
				}
			}
			return

		case client := <-h.register:
			addTo(state.byUser, client.userID, client)

		case client := <-h.unregister:
			h.removeClient(state, client)

		case m := <-h.subscribe:
			addTo(state.rooms, m.auctionID, m.client)
			h.announcePresence(state, m.auctionID)

		case m := <-h.unsubscribe:
			if removeFrom(state.rooms, m.auctionID, m.client) {
				h.announcePresence(state, m.auctionID)
			}

		case room := <-h.broadcast:
			h.deliver(state, state.rooms[room.event.AuctionID], room.event, room.skip)

		case targeted := <-h.targeted:
			h.deliver(state, state.byUser[targeted.userID], targeted.event, nil)

		case fn := <-h.inspect:
			fn(state)
		}
	}
}

// deliver writes an event to a set of clients, dropping any that cannot keep up.
func (h *Hub) deliver(state *hubState, clients map[*Client]struct{}, event Event, skip *Client) {
	if len(clients) == 0 {
		return
	}

	message := ServerMessage{
		Type:       event.Type,
		AuctionID:  event.AuctionID,
		Seq:        event.Seq,
		ServerTime: time.Now().UTC(),
		Payload:    event.Payload,
	}
	encoded, err := encode(message)
	if err != nil {
		h.log.Error("encode hub message", "type", event.Type, "error", err)
		return
	}

	// Collected first because dropping mutates the maps being ranged over.
	var slow []*Client
	for client := range clients {
		if client == skip {
			continue
		}
		if !client.trySend(encoded) {
			slow = append(slow, client)
		}
	}

	if !event.PublishedAt.IsZero() {
		metrics.BroadcastLatency.WithLabelValues("websocket").Observe(time.Since(event.PublishedAt).Seconds())
	}

	for _, client := range slow {
		h.dropped.Add(1)
		metrics.DroppedClientsTotal.Inc()
		h.log.Warn("dropping client that cannot keep up", "user_id", client.userID)
		h.removeClient(state, client)
		client.close()
	}
}

// removeClient takes a client out of every room and the user index.
func (h *Hub) removeClient(state *hubState, client *Client) {
	delete(state.byUser[client.userID], client)
	if len(state.byUser[client.userID]) == 0 {
		delete(state.byUser, client.userID)
	}

	for auctionID := range state.rooms {
		if removeFrom(state.rooms, auctionID, client) {
			h.announcePresence(state, auctionID)
		}
	}
}

// announcePresence tells a room how many clients are watching.
func (h *Hub) announcePresence(state *hubState, auctionID string) {
	viewers := int32(len(state.rooms[auctionID]))
	message := ServerMessage{
		Type:       ServerPresence,
		AuctionID:  auctionID,
		ServerTime: time.Now().UTC(),
		Payload:    PresencePayload{Viewers: viewers},
	}
	encoded, err := encode(message)
	if err != nil {
		return
	}
	// Presence is advisory, so a client that is behind simply misses this one; it is
	// not worth dropping a connection over.
	for client := range state.rooms[auctionID] {
		client.trySend(encoded)
	}
}

// Publish queues an event for everyone watching an auction.
func (h *Hub) Publish(ctx context.Context, event Event) {
	h.publish(ctx, roomEvent{event: event})
}

// PublishExcept broadcasts to a room while skipping one client, which is receiving a
// personalised copy of the same event instead.
func (h *Hub) PublishExcept(ctx context.Context, event Event, skip *Client) {
	h.publish(ctx, roomEvent{event: event, skip: skip})
}

func (h *Hub) publish(ctx context.Context, room roomEvent) {
	select {
	case h.broadcast <- room:
	case <-ctx.Done():
	}
}

// SendToUser delivers an event to one user's connections only. Used for outbid
// notices, which must not reveal to the room who was displaced.
func (h *Hub) SendToUser(ctx context.Context, userID string, event Event) {
	select {
	case h.targeted <- userEvent{userID: userID, event: event}:
	case <-ctx.Done():
	}
}

// Dropped counts clients disconnected for failing to keep up.
func (h *Hub) Dropped() int64 { return h.dropped.Load() }

// ConnectionsFor reports how many sockets a user currently has open.
func (h *Hub) ConnectionsFor(ctx context.Context, userID string) int {
	result := make(chan int, 1)
	select {
	case h.inspect <- func(state *hubState) { result <- len(state.byUser[userID]) }:
	case <-ctx.Done():
		return 0
	}
	select {
	case count := <-result:
		return count
	case <-ctx.Done():
		return 0
	}
}

// Stats is a snapshot of hub occupancy, for tests and metrics.
type Stats struct {
	Clients int
	Rooms   int
}

// Snapshot reports current occupancy.
func (h *Hub) Snapshot(ctx context.Context) Stats {
	result := make(chan Stats, 1)
	select {
	case h.inspect <- func(state *hubState) {
		clients := make(map[*Client]struct{})
		for _, set := range state.byUser {
			for client := range set {
				clients[client] = struct{}{}
			}
		}
		result <- Stats{Clients: len(clients), Rooms: len(state.rooms)}
	}:
	case <-ctx.Done():
		return Stats{}
	}
	select {
	case stats := <-result:
		return stats
	case <-ctx.Done():
		return Stats{}
	}
}

func addTo(index map[string]map[*Client]struct{}, key string, client *Client) {
	set, ok := index[key]
	if !ok {
		set = make(map[*Client]struct{})
		index[key] = set
	}
	set[client] = struct{}{}
}

// removeFrom deletes a client and reports whether it was present. Empty keys are
// deleted so the maps cannot grow without bound as auctions come and go.
func removeFrom(index map[string]map[*Client]struct{}, key string, client *Client) bool {
	set, ok := index[key]
	if !ok {
		return false
	}
	if _, present := set[client]; !present {
		return false
	}
	delete(set, client)
	if len(set) == 0 {
		delete(index, key)
	}
	return true
}
