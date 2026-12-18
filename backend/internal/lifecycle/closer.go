// Package lifecycle moves auctions through their schedule: scheduled to live, and live
// to ended.
//
// It sits above both the domain and the transports, which is why it is its own package:
// realtime already imports auction, so the closer cannot live there without a cycle.
package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"liveauction/internal/auction"
	"liveauction/internal/db/gen"
	"liveauction/internal/metrics"
	"liveauction/internal/realtime"
)

// Closer ends auctions whose time has run out, and starts ones whose time has come.
type Closer struct {
	pool      *pgxpool.Pool
	queries   *gen.Queries
	publisher *realtime.Publisher
	log       *slog.Logger

	timers *timerSet
}

// NewCloser builds the lifecycle worker.
func NewCloser(pool *pgxpool.Pool, queries *gen.Queries, publisher *realtime.Publisher, log *slog.Logger) *Closer {
	return &Closer{
		pool:      pool,
		queries:   queries,
		publisher: publisher,
		log:       log,
		timers:    newTimerSet(),
	}
}

// Outcome describes how an auction ended.
type Outcome struct {
	Status     auction.Status
	Seq        int64
	Payload    realtime.EndedPayload
	Changed    bool
	WinnerName *string
}

// CloseDue ends every auction that is past its end time, and reports how many it closed.
//
// Each auction is closed in its own short transaction rather than one long one, so a
// backlog never holds locks across the whole batch.
func (c *Closer) CloseDue(ctx context.Context, limit int32) (int, error) {
	ids, err := c.queries.ListDueAuctionIDs(ctx, limit)
	if err != nil {
		return 0, fmt.Errorf("list due auctions: %w", err)
	}

	closed := 0
	for _, id := range ids {
		outcome, err := c.Close(ctx, id)
		if err != nil {
			// One bad auction should not stop the rest of the batch.
			c.log.ErrorContext(ctx, "close auction", "auction_id", id, "error", err)
			continue
		}
		if outcome.Changed {
			closed++
		}
	}
	return closed, nil
}

// Close ends one auction if it is due.
//
// Closing is idempotent: all three mechanisms (the ticker, the precise timer and the
// lazy close on read) can race on the same auction, and a second close must not change
// the result or emit a second event.
func (c *Closer) Close(ctx context.Context, auctionID uuid.UUID) (Outcome, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return Outcome{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := gen.New(tx)

	// Claims the row only if it is still live and still due. No row means another
	// worker already has it, or it was never due — either way there is nothing to do.
	row, err := q.ClaimAuctionForClose(ctx, auctionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Outcome{}, nil
		}
		return Outcome{}, fmt.Errorf("claim auction: %w", err)
	}
	current := auction.FromModel(row)

	status, reserveMet := settle(current)
	seq := current.Seq + 1

	var winnerName *string
	if status == auction.StatusEndedSold && current.CurrentWinnerID != nil {
		if winner, err := q.GetUserByID(ctx, *current.CurrentWinnerID); err == nil {
			winnerName = &winner.DisplayName
		}
	}

	payload := realtime.EndedPayload{
		Status:          realtime.AuctionStatus(status),
		FinalPriceCents: current.CurrentPriceCents,
		WinnerName:      winnerName,
		ReserveMet:      reserveMet,
		EndedAt:         time.Now().UTC(),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Outcome{}, fmt.Errorf("encode ended event: %w", err)
	}

	if _, err := q.InsertAuctionEvent(ctx, gen.InsertAuctionEventParams{
		AuctionID: auctionID,
		Seq:       seq,
		Type:      string(realtime.ServerEnded),
		Payload:   encoded,
	}); err != nil {
		return Outcome{}, fmt.Errorf("insert ended event: %w", err)
	}

	if _, err := q.SetAuctionStatus(ctx, gen.SetAuctionStatusParams{
		Status: string(status),
		Seq:    seq,
		// No sale means no winner, even though the bids remain on record.
		ClearWinner: status == auction.StatusEndedUnsold,
		ID:          auctionID,
	}); err != nil {
		return Outcome{}, fmt.Errorf("set auction status: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Outcome{}, fmt.Errorf("commit close: %w", err)
	}

	c.timers.cancel(auctionID)

	// Published after the commit, never inside it.
	c.publisher.Lifecycle(ctx, auctionID.String(), seq, realtime.ServerEnded, payload)

	metrics.AuctionsClosedTotal.WithLabelValues(string(status)).Inc()
	c.log.InfoContext(ctx, "auction closed",
		"auction_id", auctionID, "status", status, "final_price_cents", current.CurrentPriceCents)

	return Outcome{Status: status, Seq: seq, Payload: payload, Changed: true, WinnerName: winnerName}, nil
}

// settle decides the terminal status.
//
// A reserve price that was never met means no sale even though bids exist: the seller
// said they would not part with it below that figure.
func settle(a auction.Auction) (auction.Status, bool) {
	if a.BidCount == 0 || a.CurrentWinnerID == nil {
		return auction.StatusEndedUnsold, false
	}
	if a.ReservePriceCents != nil && a.CurrentPriceCents < *a.ReservePriceCents {
		return auction.StatusEndedUnsold, false
	}
	return auction.StatusEndedSold, true
}

// CloseIfDue closes an auction that is past its end time but still marked live.
//
// This is the mechanism that keeps the app correct on a host that sleeps: the ticker is
// not running while the process is suspended, so the auction closes the instant anyone
// looks at it instead. Nobody can observe the wrong state, only a late one.
func (c *Closer) CloseIfDue(ctx context.Context, auctionID uuid.UUID) {
	if _, err := c.Close(ctx, auctionID); err != nil {
		c.log.WarnContext(ctx, "lazy close failed", "auction_id", auctionID, "error", err)
	}
}

// StartDue moves scheduled auctions into the live state.
func (c *Closer) StartDue(ctx context.Context, limit int32) (int, error) {
	ids, err := c.queries.ListStartingAuctionIDs(ctx, limit)
	if err != nil {
		return 0, fmt.Errorf("list starting auctions: %w", err)
	}

	started := 0
	for _, id := range ids {
		changed, err := c.start(ctx, id)
		if err != nil {
			c.log.ErrorContext(ctx, "start auction", "auction_id", id, "error", err)
			continue
		}
		if changed {
			started++
		}
	}
	return started, nil
}

func (c *Closer) start(ctx context.Context, auctionID uuid.UUID) (bool, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := gen.New(tx)

	row, err := q.ClaimAuctionForStart(ctx, auctionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("claim auction: %w", err)
	}
	current := auction.FromModel(row)

	if !current.Status.CanTransitionTo(auction.StatusLive) {
		return false, nil
	}

	seq := current.Seq + 1
	snapshot := realtime.StateFrom(current)
	snapshot.Status = realtime.AuctionStatus(auction.StatusLive)

	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return false, fmt.Errorf("encode started event: %w", err)
	}
	if _, err := q.InsertAuctionEvent(ctx, gen.InsertAuctionEventParams{
		AuctionID: auctionID,
		Seq:       seq,
		Type:      string(realtime.ServerStarted),
		Payload:   encoded,
	}); err != nil {
		return false, fmt.Errorf("insert started event: %w", err)
	}
	if _, err := q.SetAuctionStatus(ctx, gen.SetAuctionStatusParams{
		Status: string(auction.StatusLive),
		Seq:    seq,
		ID:     auctionID,
	}); err != nil {
		return false, fmt.Errorf("set auction status: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit start: %w", err)
	}

	c.publisher.Lifecycle(ctx, auctionID.String(), seq, realtime.ServerStarted, snapshot)
	metrics.AuctionsStartedTotal.Inc()
	c.log.InfoContext(ctx, "auction started", "auction_id", auctionID)
	return true, nil
}
