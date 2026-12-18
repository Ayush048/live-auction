package lifecycle

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"liveauction/internal/db/gen"
)

// pgInterval converts a duration for a Postgres interval parameter.
func pgInterval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

const (
	// tickInterval bounds how late a close can be when nothing else fires first.
	tickInterval = time.Second

	// batchLimit caps how many auctions one tick will try to close.
	batchLimit = 100

	// timerHorizon is how far ahead an auction gets its own precise timer. Anything
	// further out will be picked up by a later tick.
	timerHorizon = 60 * time.Second
)

// timerSet holds the per-auction timers that fire on the exact second.
//
// The ticker alone is up to a second late, which is visible when a countdown reaches
// zero and the page sits there. These close the gap.
type timerSet struct {
	mu     sync.Mutex
	timers map[uuid.UUID]*time.Timer
}

func newTimerSet() *timerSet {
	return &timerSet{timers: make(map[uuid.UUID]*time.Timer)}
}

// schedule arms a timer, replacing any existing one for the auction.
func (s *timerSet) schedule(auctionID uuid.UUID, in time.Duration, fire func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.timers[auctionID]; ok {
		existing.Stop()
	}
	s.timers[auctionID] = time.AfterFunc(in, fire)
}

func (s *timerSet) cancel(auctionID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.timers[auctionID]; ok {
		existing.Stop()
		delete(s.timers, auctionID)
	}
}

func (s *timerSet) stopAll() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for id, timer := range s.timers {
		timer.Stop()
		delete(s.timers, id)
	}
}

func (s *timerSet) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.timers)
}

// Reschedule arms a precise close for an auction whose end time just moved.
//
// Anti-sniping makes ends_at mutable, so the timer armed when the auction was first
// seen is now wrong and has to be replaced — otherwise the auction would close at the
// old time, cutting the extension short.
func (c *Closer) Reschedule(auctionID uuid.UUID, endsAt time.Time) {
	in := time.Until(endsAt)
	if in > timerHorizon {
		c.timers.cancel(auctionID)
		return
	}
	if in < 0 {
		in = 0
	}
	c.timers.schedule(auctionID, in, func() {
		// A fresh context: the request that caused this has long since finished.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 10*time.Second)
		defer cancel()
		c.CloseIfDue(ctx, auctionID)
	})
}

// Run drives the lifecycle until ctx is cancelled.
//
// Three mechanisms overlap on purpose, because each alone has a hole: this ticker is
// up to a second late and does not run while the process sleeps; the precise timers
// are exact but only cover the next minute; and the lazy close on read covers anything
// that happened while the process was not running at all.
func (c *Closer) Run(ctx context.Context) {
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	defer c.timers.stopAll()

	// Catch up immediately on start, which is what makes a restart after downtime
	// settle everything that expired in the meantime.
	c.tick(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.tick(ctx)
		}
	}
}

func (c *Closer) tick(ctx context.Context) {
	if started, err := c.StartDue(ctx, batchLimit); err != nil {
		c.log.WarnContext(ctx, "start due auctions", "error", err)
	} else if started > 0 {
		c.log.InfoContext(ctx, "auctions started", "count", started)
	}

	if closed, err := c.CloseDue(ctx, batchLimit); err != nil {
		c.log.WarnContext(ctx, "close due auctions", "error", err)
	} else if closed > 0 {
		c.log.InfoContext(ctx, "auctions closed", "count", closed)
	}

	c.armImminent(ctx)
}

// armImminent gives auctions ending within the next minute an exact timer.
func (c *Closer) armImminent(ctx context.Context) {
	rows, err := c.queries.ListImminentAuctions(ctx, gen.ListImminentAuctionsParams{
		Horizon:  pgInterval(timerHorizon),
		RowLimit: batchLimit,
	})
	if err != nil {
		c.log.WarnContext(ctx, "list imminent auctions", "error", err)
		return
	}
	for _, row := range rows {
		c.Reschedule(row.ID, row.EndsAt)
	}
}

// PendingTimers reports how many precise timers are armed, for tests.
func (c *Closer) PendingTimers() int { return c.timers.count() }
