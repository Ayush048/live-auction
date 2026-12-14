package realtime

import (
	"context"
	"sync"
	"testing"
	"time"
)

func event(auctionID string, seq int64) Event {
	return Event{AuctionID: auctionID, Seq: seq, Type: ServerBidPlaced}
}

func TestBusDeliversToEverySubscriber(t *testing.T) {
	bus := NewMemoryBus()
	ctx := context.Background()

	first, closeFirst := bus.Subscribe("auction-1")
	defer closeFirst()
	second, closeSecond := bus.Subscribe("auction-1")
	defer closeSecond()
	other, closeOther := bus.Subscribe("auction-2")
	defer closeOther()

	bus.Publish(ctx, event("auction-1", 7))

	for name, ch := range map[string]<-chan Event{"first": first, "second": second} {
		select {
		case got := <-ch:
			if got.Seq != 7 {
				t.Errorf("%s received seq %d, want 7", name, got.Seq)
			}
		case <-time.After(time.Second):
			t.Errorf("%s received nothing", name)
		}
	}

	select {
	case got := <-other:
		t.Errorf("subscriber to a different auction received %+v", got)
	default:
	}
}

// TestBusSubscribeAcrossAuctions covers the catalogue case: one connection, many rooms.
func TestBusSubscribeAcrossAuctions(t *testing.T) {
	bus := NewMemoryBus()
	ctx := context.Background()

	events, unsubscribe := bus.Subscribe("a", "b", "c")
	defer unsubscribe()

	bus.Publish(ctx, event("a", 1))
	bus.Publish(ctx, event("c", 2))

	for _, want := range []string{"a", "c"} {
		select {
		case got := <-events:
			if got.AuctionID != want {
				t.Errorf("got auction %q, want %q", got.AuctionID, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("no event for auction %q", want)
		}
	}
}

// TestBusDropsSlowConsumer is the backpressure guarantee.
//
// A subscriber that never drains must not be able to stall Publish, because the hub
// goroutine behind it serves every other client on the site.
func TestBusDropsSlowConsumer(t *testing.T) {
	bus := NewMemoryBus()
	ctx := context.Background()

	slow, closeSlow := bus.Subscribe("auction-1")
	defer closeSlow()
	healthy, closeHealthy := bus.Subscribe("auction-1")
	defer closeHealthy()

	// Drain the healthy subscriber in the background; the slow one is never read.
	received := make(chan int64, subscriberBuffer*4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range healthy {
			received <- e.Seq
		}
	}()

	total := int64(subscriberBuffer * 3)
	start := time.Now()
	for seq := int64(1); seq <= total; seq++ {
		bus.Publish(ctx, event("auction-1", seq))
	}
	elapsed := time.Since(start)

	if elapsed > time.Second {
		t.Fatalf("Publish blocked for %v; it must never wait on a slow consumer", elapsed)
	}
	if dropped := bus.Dropped(); dropped == 0 {
		t.Error("expected dropped events for the subscriber that never read")
	}

	// The healthy subscriber keeps working throughout.
	if len(slow) != subscriberBuffer {
		t.Errorf("slow subscriber buffered %d events, want it capped at %d", len(slow), subscriberBuffer)
	}
	closeHealthy()
	<-done
	if len(received) == 0 {
		t.Error("healthy subscriber received nothing while another was stalled")
	}
}

func TestBusUnsubscribeReleasesEverything(t *testing.T) {
	bus := NewMemoryBus()

	_, unsubscribe := bus.Subscribe("auction-1", "auction-2")
	if got := bus.Subscribers(); got != 1 {
		t.Fatalf("Subscribers() = %d, want 1", got)
	}

	unsubscribe()
	if got := bus.Subscribers(); got != 0 {
		t.Errorf("Subscribers() = %d after unsubscribe, want 0", got)
	}
	if got := len(bus.rooms); got != 0 {
		t.Errorf("%d rooms left behind; empty rooms must be deleted", got)
	}

	// Cleanup is idempotent: a deferred call after an explicit one must not panic.
	unsubscribe()
}

func TestBusConcurrentUse(t *testing.T) {
	bus := NewMemoryBus()
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			events, unsubscribe := bus.Subscribe("auction-1")
			defer unsubscribe()
			go func() {
				for range events {
				}
			}()
			for seq := range 20 {
				bus.Publish(ctx, event("auction-1", int64(i*20+seq)))
			}
		}(i)
	}
	wg.Wait()

	if got := bus.Subscribers(); got != 0 {
		t.Errorf("Subscribers() = %d after all unsubscribed, want 0", got)
	}
}
