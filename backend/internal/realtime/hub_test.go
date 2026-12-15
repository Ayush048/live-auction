package realtime

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func testHub(t *testing.T) (*Hub, context.Context) {
	t.Helper()
	hub := NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		hub.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("hub did not stop within 2s")
		}
	})
	return hub, ctx
}

// joinClient registers a client and subscribes it to an auction.
func joinClient(t *testing.T, hub *Hub, ctx context.Context, userID, auctionID string) *Client {
	t.Helper()
	_, cancel := context.WithCancel(ctx)
	client := &Client{userID: userID, send: make(chan []byte, sendBuffer), cancel: cancel}
	hub.register <- client
	hub.subscribe <- membership{client: client, auctionID: auctionID}
	return client
}

// drain reads messages of a given type, ignoring presence chatter.
func drain(t *testing.T, client *Client, want ServerMessageType, timeout time.Duration) *ServerMessage {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case raw := <-client.send:
			var message ServerMessage
			if err := json.Unmarshal(raw, &message); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if message.Type == want {
				return &message
			}
		case <-deadline:
			return nil
		}
	}
}

func TestHubBroadcastsToRoom(t *testing.T) {
	hub, ctx := testHub(t)
	auctionID := uuid.NewString()

	a := joinClient(t, hub, ctx, "user-a", auctionID)
	b := joinClient(t, hub, ctx, "user-b", auctionID)
	elsewhere := joinClient(t, hub, ctx, "user-c", uuid.NewString())

	hub.Publish(ctx, Event{AuctionID: auctionID, Seq: 7, Type: ServerBidPlaced, Payload: BidPlacedPayload{AmountCents: 500}})

	for name, client := range map[string]*Client{"a": a, "b": b} {
		message := drain(t, client, ServerBidPlaced, time.Second)
		if message == nil {
			t.Fatalf("client %s received no bid_placed", name)
		}
		if message.Seq != 7 {
			t.Errorf("client %s got seq %d, want 7", name, message.Seq)
		}
	}

	if message := drain(t, elsewhere, ServerBidPlaced, 200*time.Millisecond); message != nil {
		t.Error("a client in another room received the event")
	}
}

// TestHubTargetedEventStaysPrivate covers outbid notices, which must not tell the room
// who was displaced.
func TestHubTargetedEventStaysPrivate(t *testing.T) {
	hub, ctx := testHub(t)
	auctionID := uuid.NewString()

	loser := joinClient(t, hub, ctx, "user-loser", auctionID)
	bystander := joinClient(t, hub, ctx, "user-bystander", auctionID)

	hub.SendToUser(ctx, "user-loser", Event{
		AuctionID: auctionID,
		Seq:       3,
		Type:      ServerOutbid,
		Payload:   OutbidPayload{YourBidCents: 100, CurrentPriceCents: 200},
	})

	if message := drain(t, loser, ServerOutbid, time.Second); message == nil {
		t.Error("the displaced bidder did not receive the outbid notice")
	}
	if message := drain(t, bystander, ServerOutbid, 200*time.Millisecond); message != nil {
		t.Error("a bystander received another user's outbid notice")
	}
}

func TestHubPresenceTracksRoomSize(t *testing.T) {
	hub, ctx := testHub(t)
	auctionID := uuid.NewString()

	watcher := joinClient(t, hub, ctx, "user-a", auctionID)
	first := drain(t, watcher, ServerPresence, time.Second)
	if first == nil {
		t.Fatal("no presence after joining")
	}

	joinClient(t, hub, ctx, "user-b", auctionID)
	second := drain(t, watcher, ServerPresence, time.Second)
	if second == nil {
		t.Fatal("no presence after a second client joined")
	}

	payload, _ := json.Marshal(second.Payload)
	var presence PresencePayload
	_ = json.Unmarshal(payload, &presence)
	if presence.Viewers != 2 {
		t.Errorf("viewers = %d, want 2", presence.Viewers)
	}
}

// TestHubDropsSlowConsumer is the backpressure guarantee.
//
// The hub runs one goroutine for every client on the site. If it ever waits on a client
// that is not reading, every other user freezes. Deliberately breaking this (removing
// the default case in trySend) should make this test hang and then fail.
func TestHubDropsSlowConsumer(t *testing.T) {
	hub, ctx := testHub(t)
	auctionID := uuid.NewString()

	slow := joinClient(t, hub, ctx, "user-slow", auctionID)
	healthy := joinClient(t, hub, ctx, "user-healthy", auctionID)

	// Keep the healthy client drained so only the slow one backs up.
	received := make(chan struct{}, 1024)
	go func() {
		for range healthy.send {
			select {
			case received <- struct{}{}:
			default:
			}
		}
	}()

	start := time.Now()
	for seq := int64(1); seq <= sendBuffer*3; seq++ {
		hub.Publish(ctx, Event{AuctionID: auctionID, Seq: seq, Type: ServerBidPlaced, Payload: BidPlacedPayload{}})
	}

	deadline := time.After(3 * time.Second)
	for hub.Dropped() == 0 {
		select {
		case <-deadline:
			t.Fatalf("slow client was never dropped after %v; the hub is blocking on it", time.Since(start))
		case <-time.After(10 * time.Millisecond):
		}
	}

	if len(received) == 0 {
		t.Error("the healthy client received nothing while another was stalled")
	}
	_ = slow
}

func TestHubConcurrentRegistration(t *testing.T) {
	hub, ctx := testHub(t)
	auctionID := uuid.NewString()

	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			client := joinClient(t, hub, ctx, uuid.NewString(), auctionID)
			go func() {
				for range client.send {
				}
			}()
			hub.Publish(ctx, Event{AuctionID: auctionID, Seq: int64(i), Type: ServerBidPlaced, Payload: BidPlacedPayload{}})
			hub.unsubscribe <- membership{client: client, auctionID: auctionID}
			hub.unregister <- client
			close(client.send)
		}(i)
	}
	wg.Wait()

	stats := hub.Snapshot(ctx)
	if stats.Clients != 0 {
		t.Errorf("clients = %d after all unregistered, want 0", stats.Clients)
	}
	if stats.Rooms != 0 {
		t.Errorf("rooms = %d after all unsubscribed, want 0; empty rooms must be deleted", stats.Rooms)
	}
}

func TestHubConnectionsForEnforcesCap(t *testing.T) {
	hub, ctx := testHub(t)
	const userID = "user-many"

	for i := range maxConnectionsPerUser {
		if got := hub.ConnectionsFor(ctx, userID); got != i {
			t.Fatalf("ConnectionsFor = %d, want %d", got, i)
		}
		joinClient(t, hub, ctx, userID, uuid.NewString())
	}
	if got := hub.ConnectionsFor(ctx, userID); got != maxConnectionsPerUser {
		t.Errorf("ConnectionsFor = %d, want %d", got, maxConnectionsPerUser)
	}
}
