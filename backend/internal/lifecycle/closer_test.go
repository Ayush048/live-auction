package lifecycle_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"liveauction/internal/auction"
	"liveauction/internal/bid"
	"liveauction/internal/db/gen"
	"liveauction/internal/lifecycle"
	"liveauction/internal/realtime"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://liveauction:devpassword@localhost:5432/liveauction?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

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
	pool    *pgxpool.Pool
	queries *gen.Queries
	closer  *lifecycle.Closer
	bids    *bid.Service
	seller  gen.User
	bidder  gen.User
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testPool(t)
	queries := gen.New(pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	hub := realtime.NewHub(log)
	ctx, cancel := context.WithCancel(context.Background())
	hubDone := make(chan struct{})
	go func() { defer close(hubDone); hub.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-hubDone })

	publisher := realtime.NewPublisher(hub, realtime.NewMemoryBus())

	newUser := func(label string) gen.User {
		u, err := queries.CreateUser(context.Background(), gen.CreateUserParams{
			Email:        label + "-" + uuid.NewString() + "@test.local",
			PasswordHash: "test",
			DisplayName:  label,
		})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", u.ID)
		})
		return u
	}

	return &fixture{
		pool:    pool,
		queries: queries,
		closer:  lifecycle.NewCloser(pool, queries, publisher, log),
		bids:    bid.NewService(pool),
		seller:  newUser("seller"),
		bidder:  newUser("bidder"),
	}
}

type auctionOpt func(*gen.CreateAuctionParams)

func endsIn(d time.Duration) auctionOpt {
	return func(p *gen.CreateAuctionParams) { p.EndsAt = time.Now().UTC().Add(d) }
}

func withReserve(cents int64) auctionOpt {
	return func(p *gen.CreateAuctionParams) { p.ReservePriceCents = &cents }
}

func scheduled(startsIn time.Duration) auctionOpt {
	return func(p *gen.CreateAuctionParams) {
		p.Status = string(auction.StatusScheduled)
		p.StartsAt = time.Now().UTC().Add(startsIn)
	}
}

func (f *fixture) newAuction(t *testing.T, opts ...auctionOpt) gen.Auction {
	t.Helper()
	params := gen.CreateAuctionParams{
		SellerID:          f.seller.ID,
		Title:             "Lifecycle lot " + uuid.NewString(),
		StartPriceCents:   10_000_00,
		MinIncrementCents: 100_00,
		StartsAt:          time.Now().UTC().Add(-time.Hour),
		EndsAt:            time.Now().UTC().Add(time.Hour),
		Status:            string(auction.StatusLive),
	}
	for _, opt := range opts {
		opt(&params)
	}
	created, err := f.queries.CreateAuction(context.Background(), params)
	if err != nil {
		t.Fatalf("create auction: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM auctions WHERE id = $1", created.ID)
	})
	return created
}

func (f *fixture) placeBid(t *testing.T, auctionID uuid.UUID, amount int64) {
	t.Helper()
	if _, err := f.bids.Place(context.Background(), bid.Params{
		AuctionID:      auctionID,
		BidderID:       f.bidder.ID,
		BidderName:     f.bidder.DisplayName,
		AmountCents:    amount,
		IdempotencyKey: uuid.NewString(),
	}); err != nil {
		t.Fatalf("place bid: %v", err)
	}
}

// expire pushes an auction's end time into the past, which is how a test gets a due
// auction without waiting. Bids extend the end time, so this runs after bidding.
func (f *fixture) expire(t *testing.T, id uuid.UUID) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(),
		"UPDATE auctions SET ends_at = now() - interval '1 second' WHERE id = $1", id); err != nil {
		t.Fatalf("expire auction: %v", err)
	}
}

func (f *fixture) reload(t *testing.T, id uuid.UUID) auction.Auction {
	t.Helper()
	row, err := f.queries.GetAuctionByID(context.Background(), id)
	if err != nil {
		t.Fatalf("reload auction: %v", err)
	}
	return auction.FromModel(row.Auction)
}

func (f *fixture) endedEvents(t *testing.T, id uuid.UUID) int {
	t.Helper()
	var count int
	err := f.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM auction_events WHERE auction_id = $1 AND type = 'ended'", id).Scan(&count)
	if err != nil {
		t.Fatalf("count ended events: %v", err)
	}
	return count
}

func TestCloseDeterminesOutcome(t *testing.T) {
	t.Run("sold when bids clear the reserve", func(t *testing.T) {
		f := newFixture(t)
		created := f.newAuction(t, withReserve(10_000_00))
		f.placeBid(t, created.ID, 12_000_00)
		f.expire(t, created.ID)

		outcome, err := f.closer.Close(context.Background(), created.ID)
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
		if outcome.Status != auction.StatusEndedSold {
			t.Errorf("status = %s, want ended_sold", outcome.Status)
		}
		if !outcome.Payload.ReserveMet {
			t.Error("ReserveMet = false, want true")
		}
		if outcome.WinnerName == nil || *outcome.WinnerName != f.bidder.DisplayName {
			t.Errorf("winner = %v, want %q", outcome.WinnerName, f.bidder.DisplayName)
		}
	})

	t.Run("unsold when the reserve is never met", func(t *testing.T) {
		f := newFixture(t)
		created := f.newAuction(t, withReserve(50_000_00))
		f.placeBid(t, created.ID, 10_000_00)
		f.expire(t, created.ID)

		outcome, err := f.closer.Close(context.Background(), created.ID)
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
		if outcome.Status != auction.StatusEndedUnsold {
			t.Errorf("status = %s, want ended_unsold even though a bid exists", outcome.Status)
		}
		if outcome.Payload.ReserveMet {
			t.Error("ReserveMet = true, want false")
		}
		if outcome.WinnerName != nil {
			t.Errorf("winner = %v, want none when the reserve was not met", *outcome.WinnerName)
		}
		// The row must not keep naming a winner either, or the UI announces one.
		if final := f.reload(t, created.ID); final.CurrentWinnerID != nil {
			t.Error("current_winner_id still set on an unsold auction")
		}
	})

	t.Run("unsold with no bids", func(t *testing.T) {
		f := newFixture(t)
		created := f.newAuction(t, endsIn(-time.Second))

		outcome, err := f.closer.Close(context.Background(), created.ID)
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
		if outcome.Status != auction.StatusEndedUnsold {
			t.Errorf("status = %s, want ended_unsold", outcome.Status)
		}
	})
}

// TestCloseIsIdempotent matters because three mechanisms can race on one auction: the
// ticker, the precise timer, and the lazy close on read.
func TestCloseIsIdempotent(t *testing.T) {
	f := newFixture(t)
	created := f.newAuction(t)
	f.placeBid(t, created.ID, 10_000_00)
	f.expire(t, created.ID)

	first, err := f.closer.Close(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("first close: %v", err)
	}
	if !first.Changed {
		t.Fatal("first close reported no change")
	}

	second, err := f.closer.Close(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("second close: %v", err)
	}
	if second.Changed {
		t.Error("second close changed the auction; closing must be idempotent")
	}

	if got := f.endedEvents(t, created.ID); got != 1 {
		t.Errorf("ended events = %d, want exactly 1", got)
	}

	final := f.reload(t, created.ID)
	if final.Status != first.Status {
		t.Errorf("status changed on the second close: %s -> %s", first.Status, final.Status)
	}
}

// TestCloseConcurrent simulates several instances racing, which is what SKIP LOCKED is
// there to make safe.
func TestCloseConcurrent(t *testing.T) {
	const workers = 8
	f := newFixture(t)
	created := f.newAuction(t)
	f.placeBid(t, created.ID, 10_000_00)
	f.expire(t, created.ID)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		changed int
		failed  []error
	)
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			outcome, err := f.closer.Close(context.Background(), created.ID)

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed = append(failed, err)
				return
			}
			if outcome.Changed {
				changed++
			}
		}()
	}
	close(start)
	wg.Wait()

	if len(failed) > 0 {
		t.Fatalf("unexpected errors: %v", failed)
	}
	if changed != 1 {
		t.Errorf("%d workers closed the auction, want exactly 1", changed)
	}
	if got := f.endedEvents(t, created.ID); got != 1 {
		t.Errorf("ended events = %d, want exactly 1", got)
	}
}

// TestCloseRacesBid fires a bid and a close at the same instant, repeatedly.
//
// Both outcomes are legitimate — the bid lands first and extends the auction, or the
// close lands first and the bid is rejected. What must never happen is a bid recorded
// against an auction that has already ended.
func TestCloseRacesBid(t *testing.T) {
	for range 40 {
		f := newFixture(t)
		created := f.newAuction(t, endsIn(-time.Millisecond))

		var wg sync.WaitGroup
		var bidErr error
		wg.Add(2)
		start := make(chan struct{})

		go func() {
			defer wg.Done()
			<-start
			_, bidErr = f.bids.Place(context.Background(), bid.Params{
				AuctionID:      created.ID,
				BidderID:       f.bidder.ID,
				BidderName:     f.bidder.DisplayName,
				AmountCents:    10_000_00,
				IdempotencyKey: uuid.NewString(),
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _ = f.closer.Close(context.Background(), created.ID)
		}()

		close(start)
		wg.Wait()

		final := f.reload(t, created.ID)
		if bidErr == nil && final.BidCount == 0 {
			t.Fatal("bid reported success but was not recorded")
		}
		if bidErr != nil && final.BidCount != 0 {
			t.Fatalf("bid was rejected (%v) but a bid row exists", bidErr)
		}
		if got := f.endedEvents(t, created.ID); got > 1 {
			t.Fatalf("ended events = %d, want at most 1", got)
		}
	}
}

func TestStartDueMovesScheduledToLive(t *testing.T) {
	f := newFixture(t)
	created := f.newAuction(t, scheduled(-time.Minute))

	if _, err := f.closer.StartDue(context.Background(), 100); err != nil {
		t.Fatalf("StartDue: %v", err)
	}

	final := f.reload(t, created.ID)
	if final.Status != auction.StatusLive {
		t.Errorf("status = %s, want live", final.Status)
	}
	if final.Seq != created.Seq+1 {
		t.Errorf("seq = %d, want %d", final.Seq, created.Seq+1)
	}

	// Bidding now works, which is the point of starting.
	f.placeBid(t, created.ID, 10_000_00)
}

// TestCloseDueCatchesUpAfterDowntime is the sleeping-host case from the deployment
// plan: the process was not running when these auctions expired.
func TestCloseDueCatchesUpAfterDowntime(t *testing.T) {
	f := newFixture(t)
	var ids []uuid.UUID
	for range 3 {
		created := f.newAuction(t, endsIn(-2*time.Minute))
		ids = append(ids, created.ID)
	}

	if _, err := f.closer.CloseDue(context.Background(), 100); err != nil {
		t.Fatalf("CloseDue: %v", err)
	}

	for _, id := range ids {
		final := f.reload(t, id)
		if !final.Status.Terminal() {
			t.Errorf("auction %s is still %s after catch-up", id, final.Status)
		}
		if got := f.endedEvents(t, id); got != 1 {
			t.Errorf("auction %s has %d ended events, want 1", id, got)
		}
	}
}

func TestRescheduleTracksExtension(t *testing.T) {
	f := newFixture(t)
	created := f.newAuction(t, endsIn(30*time.Minute))

	// Too far out to be worth a timer.
	f.closer.Reschedule(created.ID, time.Now().Add(30*time.Minute))
	if got := f.closer.PendingTimers(); got != 0 {
		t.Errorf("timers = %d for a distant auction, want 0", got)
	}

	f.closer.Reschedule(created.ID, time.Now().Add(20*time.Second))
	if got := f.closer.PendingTimers(); got != 1 {
		t.Errorf("timers = %d after arming, want 1", got)
	}

	// Rearming must replace rather than accumulate, or an extension would leave the
	// old timer to close the auction early.
	f.closer.Reschedule(created.ID, time.Now().Add(50*time.Second))
	if got := f.closer.PendingTimers(); got != 1 {
		t.Errorf("timers = %d after rescheduling, want 1", got)
	}
}
