package bid_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"liveauction/internal/auction"
	"liveauction/internal/bid"
	"liveauction/internal/db/gen"
)

// These tests run against a real Postgres, because the behaviour under test is row
// locking and there is no way to exercise that with a fake. Phase 6 replaces the shared
// dev database with testcontainers.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://liveauction:devpassword@localhost:5432/liveauction?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type fixture struct {
	q       *gen.Queries
	svc     *bid.Service
	seller  gen.User
	bidders []gen.User
	auction gen.Auction
}

type auctionOpt func(*gen.CreateAuctionParams)

func endingIn(d time.Duration) auctionOpt {
	return func(p *gen.CreateAuctionParams) { p.EndsAt = time.Now().UTC().Add(d) }
}

func withStatus(s auction.Status) auctionOpt {
	return func(p *gen.CreateAuctionParams) { p.Status = string(s) }
}

func withPricing(start, increment int64) auctionOpt {
	return func(p *gen.CreateAuctionParams) {
		p.StartPriceCents = start
		p.MinIncrementCents = increment
	}
}

func newFixture(t *testing.T, bidderCount int, opts ...auctionOpt) *fixture {
	t.Helper()
	ctx := context.Background()
	pool := testPool(t)
	q := gen.New(pool)

	newUser := func(label string) gen.User {
		u, err := q.CreateUser(ctx, gen.CreateUserParams{
			Email:        label + "-" + uuid.NewString() + "@test.local",
			PasswordHash: "test",
			DisplayName:  label,
		})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		return u
	}

	seller := newUser("seller")
	bidders := make([]gen.User, bidderCount)
	for i := range bidders {
		bidders[i] = newUser("bidder")
	}

	params := gen.CreateAuctionParams{
		SellerID:          seller.ID,
		Title:             "Test lot " + uuid.NewString(),
		Description:       "fixture",
		StartPriceCents:   10_000_00,
		MinIncrementCents: 100_00,
		StartsAt:          time.Now().UTC().Add(-time.Hour),
		EndsAt:            time.Now().UTC().Add(time.Hour),
		Status:            string(auction.StatusLive),
	}
	for _, opt := range opts {
		opt(&params)
	}
	created, err := q.CreateAuction(ctx, params)
	if err != nil {
		t.Fatalf("create auction: %v", err)
	}

	t.Cleanup(func() {
		cleanup := context.Background()
		// Bids and events cascade from the auction.
		_, _ = pool.Exec(cleanup, "DELETE FROM auctions WHERE id = $1", created.ID)
		ids := []uuid.UUID{seller.ID}
		for _, b := range bidders {
			ids = append(ids, b.ID)
		}
		_, _ = pool.Exec(cleanup, "DELETE FROM users WHERE id = ANY($1)", ids)
	})

	return &fixture{q: q, svc: bid.NewService(pool), seller: seller, bidders: bidders, auction: created}
}

func (f *fixture) place(t *testing.T, bidder gen.User, amount int64) (bid.Result, error) {
	t.Helper()
	return f.svc.PlaceBid(context.Background(), bid.Params{
		AuctionID:      f.auction.ID,
		BidderID:       bidder.ID,
		BidderName:     bidder.DisplayName,
		AmountCents:    amount,
		IdempotencyKey: uuid.NewString(),
	})
}

// TestPlaceBid_Concurrent is the most important test in the project.
//
// Fifty goroutines bid simultaneously on one auction. The row lock must serialize them
// so that exactly one bidder holds the auction at the end, the recorded price is the
// highest accepted bid, and the counters agree with the rows actually written.
//
// Sanity check when changing the bid path: remove FOR UPDATE from GetAuctionForUpdate
// and this test must start failing. If it still passes, it is not testing anything.
func TestPlaceBid_Concurrent(t *testing.T) {
	const goroutines = 50
	f := newFixture(t, 5)

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		accepted  []int64
		rejected  int
		unexpated []error
	)

	start := make(chan struct{})
	for i := range goroutines {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			amount := f.auction.StartPriceCents + int64(i)*f.auction.MinIncrementCents
			<-start // release everyone at once to maximise contention
			result, err := f.place(t, f.bidders[i%len(f.bidders)], amount)

			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted = append(accepted, result.Bid.AmountCents)
			case errors.Is(err, bid.ErrTooLow):
				rejected++
			default:
				unexpated = append(unexpated, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if len(unexpated) > 0 {
		t.Fatalf("unexpected errors: %v", unexpated)
	}
	if len(accepted) == 0 {
		t.Fatal("no bid was accepted")
	}
	if len(accepted)+rejected != goroutines {
		t.Fatalf("accounted for %d results, want %d", len(accepted)+rejected, goroutines)
	}

	ctx := context.Background()
	final, err := f.q.GetAuctionByID(ctx, f.auction.ID)
	if err != nil {
		t.Fatalf("reload auction: %v", err)
	}

	var highest int64
	for _, amount := range accepted {
		if amount > highest {
			highest = amount
		}
	}

	if final.Auction.CurrentPriceCents != highest {
		t.Errorf("current price = %d, want the highest accepted bid %d", final.Auction.CurrentPriceCents, highest)
	}
	if final.Auction.CurrentWinnerID == nil {
		t.Fatal("auction has no winner after bidding")
	}

	rowCount, err := f.q.CountBidsForAuction(ctx, f.auction.ID)
	if err != nil {
		t.Fatalf("count bids: %v", err)
	}
	if rowCount != int64(len(accepted)) {
		t.Errorf("bids table has %d rows, want %d", rowCount, len(accepted))
	}
	if int64(final.Auction.BidCount) != rowCount {
		t.Errorf("bid_count = %d, want %d", final.Auction.BidCount, rowCount)
	}

	// Exactly one winner: the top bid must belong to the recorded winner.
	bids, err := f.q.ListBidsForAuction(ctx, gen.ListBidsForAuctionParams{AuctionID: f.auction.ID, RowLimit: 1000})
	if err != nil {
		t.Fatalf("list bids: %v", err)
	}
	seen := make(map[int64]bool, len(bids))
	var topBidder uuid.UUID
	for _, row := range bids {
		if seen[row.Bid.Seq] {
			t.Fatalf("duplicate seq %d", row.Bid.Seq)
		}
		seen[row.Bid.Seq] = true
		if row.Bid.AmountCents == highest {
			topBidder = row.Bid.BidderID
		}
	}
	if topBidder != *final.Auction.CurrentWinnerID {
		t.Errorf("winner %s does not hold the highest bid (%s)", *final.Auction.CurrentWinnerID, topBidder)
	}

	// seq is allocated under the same lock, so it must be contiguous from 1.
	for i := int64(1); i <= int64(len(accepted)); i++ {
		if !seen[i] {
			t.Errorf("missing seq %d; sequence is not contiguous", i)
		}
	}
	if final.Auction.Seq != int64(len(accepted)) {
		t.Errorf("auction seq = %d, want %d", final.Auction.Seq, len(accepted))
	}
}

// TestPlaceBid_IdempotentConcurrent sends the same key from many goroutines at once.
// Exactly one row may be created and every caller must see the same bid.
func TestPlaceBid_IdempotentConcurrent(t *testing.T) {
	const goroutines = 20
	f := newFixture(t, 1)
	key := uuid.NewString()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []bid.Result
		failed  []error
	)
	start := make(chan struct{})
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := f.svc.PlaceBid(context.Background(), bid.Params{
				AuctionID:      f.auction.ID,
				BidderID:       f.bidders[0].ID,
				BidderName:     f.bidders[0].DisplayName,
				AmountCents:    f.auction.StartPriceCents,
				IdempotencyKey: key,
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed = append(failed, err)
				return
			}
			results = append(results, result)
		}()
	}
	close(start)
	wg.Wait()

	if len(failed) > 0 {
		t.Fatalf("unexpected errors: %v", failed)
	}
	rowCount, err := f.q.CountBidsForAuction(context.Background(), f.auction.ID)
	if err != nil {
		t.Fatalf("count bids: %v", err)
	}
	if rowCount != 1 {
		t.Fatalf("idempotency key created %d rows, want 1", rowCount)
	}

	first := results[0].Bid.ID
	replays := 0
	for _, r := range results {
		if r.Bid.ID != first {
			t.Fatalf("callers saw different bid ids: %s and %s", first, r.Bid.ID)
		}
		if r.Replayed {
			replays++
		}
	}
	if replays != goroutines-1 {
		t.Errorf("%d callers reported a replay, want %d", replays, goroutines-1)
	}
}

func TestPlaceBid_Validation(t *testing.T) {
	t.Run("below the minimum next bid", func(t *testing.T) {
		f := newFixture(t, 1, withPricing(10_000_00, 500_00))
		if _, err := f.place(t, f.bidders[0], 9_999_00); !errors.Is(err, bid.ErrTooLow) {
			t.Fatalf("got %v, want ErrTooLow", err)
		}
		// First bid may equal the start price exactly.
		if _, err := f.place(t, f.bidders[0], 10_000_00); err != nil {
			t.Fatalf("start price bid rejected: %v", err)
		}
		// The next must clear the increment.
		if _, err := f.place(t, f.bidders[0], 10_400_00); !errors.Is(err, bid.ErrTooLow) {
			t.Fatalf("got %v, want ErrTooLow", err)
		}
		if _, err := f.place(t, f.bidders[0], 10_500_00); err != nil {
			t.Fatalf("increment bid rejected: %v", err)
		}
	})

	t.Run("seller cannot bid on their own auction", func(t *testing.T) {
		f := newFixture(t, 1)
		if _, err := f.place(t, f.seller, 50_000_00); !errors.Is(err, bid.ErrSelfBid) {
			t.Fatalf("got %v, want ErrSelfBid", err)
		}
	})

	t.Run("auction that has already ended", func(t *testing.T) {
		f := newFixture(t, 1, endingIn(-time.Minute))
		if _, err := f.place(t, f.bidders[0], 50_000_00); !errors.Is(err, auction.ErrEnded) {
			t.Fatalf("got %v, want ErrEnded", err)
		}
	})

	t.Run("auction that is not live", func(t *testing.T) {
		f := newFixture(t, 1, withStatus(auction.StatusScheduled))
		if _, err := f.place(t, f.bidders[0], 50_000_00); !errors.Is(err, auction.ErrNotLive) {
			t.Fatalf("got %v, want ErrNotLive", err)
		}
	})

	t.Run("unknown auction", func(t *testing.T) {
		f := newFixture(t, 1)
		_, err := f.svc.PlaceBid(context.Background(), bid.Params{
			AuctionID:      uuid.New(),
			BidderID:       f.bidders[0].ID,
			AmountCents:    50_000_00,
			IdempotencyKey: uuid.NewString(),
		})
		if !errors.Is(err, auction.ErrNotFound) {
			t.Fatalf("got %v, want ErrNotFound", err)
		}
	})

	t.Run("missing idempotency key", func(t *testing.T) {
		f := newFixture(t, 1)
		_, err := f.svc.PlaceBid(context.Background(), bid.Params{
			AuctionID:   f.auction.ID,
			BidderID:    f.bidders[0].ID,
			AmountCents: 50_000_00,
		})
		if !errors.Is(err, bid.ErrMissingIdempotency) {
			t.Fatalf("got %v, want ErrMissingIdempotency", err)
		}
	})
}

// TestPlaceBid_AntiSnipe covers the extension rule that Phase 5 surfaces as an event.
func TestPlaceBid_AntiSnipe(t *testing.T) {
	t.Run("bid in the final seconds extends the auction", func(t *testing.T) {
		f := newFixture(t, 1, endingIn(10*time.Second))
		result, err := f.place(t, f.bidders[0], f.auction.StartPriceCents)
		if err != nil {
			t.Fatalf("place bid: %v", err)
		}
		if !result.Extended {
			t.Error("Extended = false, want true for a bid inside the final 30s")
		}
		if !result.Auction.EndsAt.After(f.auction.EndsAt) {
			t.Errorf("ends_at did not move: %v -> %v", f.auction.EndsAt, result.Auction.EndsAt)
		}
		if remaining := time.Until(result.Auction.EndsAt); remaining < 25*time.Second {
			t.Errorf("extension left only %v, want about 30s", remaining)
		}
	})

	t.Run("an early bid does not extend", func(t *testing.T) {
		f := newFixture(t, 1, endingIn(time.Hour))
		result, err := f.place(t, f.bidders[0], f.auction.StartPriceCents)
		if err != nil {
			t.Fatalf("place bid: %v", err)
		}
		if result.Extended {
			t.Error("Extended = true, want false well before the close")
		}
		if !result.Auction.EndsAt.Equal(f.auction.EndsAt) {
			t.Errorf("ends_at moved unexpectedly: %v -> %v", f.auction.EndsAt, result.Auction.EndsAt)
		}
	})
}

// TestPlaceBid_WritesEventAfterCommit asserts the auction_events row that Phase 2 will
// replay to reconnecting clients is written with the same seq as the bid.
func TestPlaceBid_WritesEvent(t *testing.T) {
	f := newFixture(t, 1)
	result, err := f.place(t, f.bidders[0], f.auction.StartPriceCents)
	if err != nil {
		t.Fatalf("place bid: %v", err)
	}
	events, err := f.q.GetEventsSince(context.Background(), gen.GetEventsSinceParams{
		AuctionID: f.auction.ID,
		SinceSeq:  0,
		RowLimit:  10,
	})
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if events[0].Seq != result.Seq {
		t.Errorf("event seq = %d, bid seq = %d", events[0].Seq, result.Seq)
	}
	if events[0].Type != "bid_placed" {
		t.Errorf("event type = %q, want bid_placed", events[0].Type)
	}
	// The idempotency key is one bidder's and must not reach other subscribers.
	if bytes.Contains(events[0].Payload, []byte("idempotencyKey")) {
		t.Error("stored event payload leaks the idempotency key")
	}
}
