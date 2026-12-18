// Package bid implements bid placement.
//
// The whole package exists to make one operation correct under concurrency: two people
// bidding the same amount at the same instant must not both win. See
// docs/ARCHITECTURE.md §4.
package bid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"liveauction/internal/auction"
	"liveauction/internal/db/gen"
	"liveauction/internal/metrics"
	"liveauction/internal/realtime"
)

// Errors specific to placing a bid. Lifecycle errors come from the auction package.
var (
	ErrTooLow             = errors.New("bid is below the minimum next bid")
	ErrSelfBid            = errors.New("seller cannot bid on their own auction")
	ErrMissingIdempotency = errors.New("idempotency key is required")
)

// Params describes a bid attempt.
//
// BidderName is supplied by the caller rather than looked up here, so that no extra
// query runs while the auction row lock is held. From Phase 3 it comes from the token.
type Params struct {
	AuctionID      uuid.UUID
	BidderID       uuid.UUID
	BidderName     string
	AmountCents    int64
	IdempotencyKey string
}

// Result is the outcome of a successful bid.
//
// Replayed is true when the idempotency key matched an existing bid, meaning nothing
// was written and the original result is being returned again.
type Result struct {
	Bid     gen.Bid
	Auction auction.Auction
	Seq     int64

	// Event is the payload that was recorded for this bid, ready for the caller to
	// publish once this call has returned. Zero when Replayed is true, because a replay
	// changed nothing and must not be broadcast again.
	Event realtime.BidPlacedPayload

	// PreviousWinnerID held the lead before this bid, if anyone did. They are the one
	// who gets a targeted outbid notice.
	PreviousWinnerID   *uuid.UUID
	PreviousPriceCents int64

	// Extended is set when anti-sniping pushed the end time out. The extension carries
	// its own sequence number and event payload.
	Extended       bool
	ExtendedSeq    int64
	ExtensionEvent realtime.ExtendedPayload

	Replayed bool
}

// Service places bids.
type Service struct {
	pool *pgxpool.Pool
}

// NewService builds a bid service over the given pool.
func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// PlaceBid validates and records a bid in a single transaction.
//
// The auction row is locked with SELECT ... FOR UPDATE before anything is read or
// written, which serializes concurrent bidders. Everything between BEGIN and COMMIT is
// database work only: no network calls, no sleeps, no event publishing. Callers publish
// the resulting events *after* this returns, because a broadcast from inside the
// transaction would announce a bid that a rollback then erases.
func (s *Service) Place(ctx context.Context, p Params) (Result, error) {
	if p.IdempotencyKey == "" {
		return Result{}, ErrMissingIdempotency
	}
	if p.AmountCents <= 0 {
		return Result{}, ErrTooLow
	}

	started := time.Now()
	defer func() { metrics.BidTxDuration.Observe(time.Since(started).Seconds()) }()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("begin transaction: %w", err)
	}
	// No-op once the transaction has committed; guarantees cleanup on every error path.
	defer func() { _ = tx.Rollback(ctx) }()

	q := gen.New(tx)

	// Take the lock first. Every check and write below is serialized behind it.
	locked, err := q.GetAuctionForUpdate(ctx, p.AuctionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Result{}, auction.ErrNotFound
		}
		return Result{}, fmt.Errorf("lock auction: %w", err)
	}
	current := auction.FromModel(locked)

	// Idempotency is checked under the lock, so two concurrent retries of the same key
	// cannot both get past it.
	existing, err := q.GetBidByIdempotencyKey(ctx, gen.GetBidByIdempotencyKeyParams{
		AuctionID:      p.AuctionID,
		IdempotencyKey: p.IdempotencyKey,
	})
	switch {
	case err == nil:
		if err := tx.Commit(ctx); err != nil {
			return Result{}, fmt.Errorf("commit replayed bid: %w", err)
		}
		return Result{Bid: existing, Auction: current, Seq: existing.Seq, Replayed: true}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return Result{}, fmt.Errorf("look up idempotency key: %w", err)
	}

	now := time.Now().UTC()
	switch {
	case current.Status != auction.StatusLive:
		return Result{}, auction.ErrNotLive
	case current.Ended(now):
		return Result{}, auction.ErrEnded
	case current.SellerID == p.BidderID:
		return Result{}, ErrSelfBid
	case p.AmountCents < auction.MinNextBid(current):
		return Result{}, ErrTooLow
	}

	seq := current.Seq + 1

	placed, err := q.InsertBid(ctx, gen.InsertBidParams{
		AuctionID:      p.AuctionID,
		BidderID:       p.BidderID,
		AmountCents:    p.AmountCents,
		IdempotencyKey: p.IdempotencyKey,
		Seq:            seq,
	})
	if err != nil {
		return Result{}, fmt.Errorf("insert bid: %w", err)
	}

	updatedRow, err := q.UpdateAuctionAfterBid(ctx, gen.UpdateAuctionAfterBidParams{
		AmountCents: p.AmountCents,
		BidderID:    &p.BidderID,
		Seq:         seq,
		ID:          p.AuctionID,
	})
	if err != nil {
		return Result{}, fmt.Errorf("update auction: %w", err)
	}
	updated := auction.FromModel(updatedRow)
	extended := updated.EndsAt.After(current.EndsAt)

	// An extension is a second thing that happened, so it gets its own sequence
	// number. Reusing the bid's would break the client rule of discarding anything at
	// or below the last seq applied — the extension would be dropped as stale.
	extendedSeq := seq
	if extended {
		extendedSeq = seq + 1
	}

	// The idempotency key is deliberately not stored on the event: auction_events is
	// replayed to every subscriber, and the key belongs to one bidder. It is attached
	// to the live message delivered to that bidder instead.
	event := realtime.BidPlacedPayload{
		BidID:           placed.ID.String(),
		BidderName:      p.BidderName,
		AmountCents:     placed.AmountCents,
		BidCount:        updated.BidCount,
		MinNextBidCents: auction.MinNextBid(updated),
		EndsAt:          updated.EndsAt,
		CreatedAt:       placed.CreatedAt,
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return Result{}, fmt.Errorf("encode bid event: %w", err)
	}

	if _, err := q.InsertAuctionEvent(ctx, gen.InsertAuctionEventParams{
		AuctionID: p.AuctionID,
		Seq:       seq,
		Type:      string(realtime.ServerBidPlaced),
		Payload:   payload,
	}); err != nil {
		return Result{}, fmt.Errorf("insert auction event: %w", err)
	}

	extensionEvent := realtime.ExtendedPayload{
		EndsAt:         updated.EndsAt,
		ExtendedBySecs: int32(updated.EndsAt.Sub(current.EndsAt).Round(time.Second).Seconds()),
	}
	if extended {
		extensionPayload, err := json.Marshal(extensionEvent)
		if err != nil {
			return Result{}, fmt.Errorf("encode extension event: %w", err)
		}
		if _, err := q.InsertAuctionEvent(ctx, gen.InsertAuctionEventParams{
			AuctionID: p.AuctionID,
			Seq:       extendedSeq,
			Type:      string(realtime.ServerExtended),
			Payload:   extensionPayload,
		}); err != nil {
			return Result{}, fmt.Errorf("insert extension event: %w", err)
		}
		if err := q.BumpAuctionSeq(ctx, gen.BumpAuctionSeqParams{Seq: extendedSeq, ID: p.AuctionID}); err != nil {
			return Result{}, fmt.Errorf("bump auction seq: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("commit bid: %w", err)
	}

	return Result{
		Bid:                placed,
		Auction:            updated,
		Seq:                seq,
		Event:              event,
		PreviousWinnerID:   current.CurrentWinnerID,
		PreviousPriceCents: current.CurrentPriceCents,
		Extended:           extended,
		ExtendedSeq:        extendedSeq,
		ExtensionEvent:     extensionEvent,
	}, nil
}

// PlaceBid adapts the service to realtime.BidPlacer so the WebSocket can place bids
// without realtime importing this package, which would be an import cycle.
//
// Domain errors are wrapped with a client-facing code here, where the sentinels are
// defined, rather than being re-derived by each transport.
func (s *Service) PlaceBid(ctx context.Context, req realtime.BidRequest) (realtime.BidOutcome, error) {
	result, err := s.Place(ctx, Params{
		AuctionID:      req.AuctionID,
		BidderID:       req.BidderID,
		BidderName:     req.BidderName,
		AmountCents:    req.AmountCents,
		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		return realtime.BidOutcome{}, codeFor(err)
	}
	metrics.BidsTotal.WithLabelValues("accepted").Inc()

	return result.Outcome(req.BidderID), nil
}

// Outcome converts a result into the publishable shape.
//
// Both transports go through this, so neither can forget a field — the extension
// events were silently dropped when each built the struct by hand.
func (r Result) Outcome(bidderID uuid.UUID) realtime.BidOutcome {
	return realtime.BidOutcome{
		Seq:                r.Seq,
		BidderID:           bidderID,
		Event:              r.Event,
		Replayed:           r.Replayed,
		PreviousWinnerID:   r.PreviousWinnerID,
		PreviousPriceCents: r.PreviousPriceCents,
		Extended:           r.Extended,
		ExtendedSeq:        r.ExtendedSeq,
		ExtensionEvent:     r.ExtensionEvent,
	}
}

// codeFor maps a domain error to the code clients branch on.
func codeFor(err error) error {
	metrics.BidsTotal.WithLabelValues(resultLabel(err)).Inc()

	switch {
	case errors.Is(err, auction.ErrNotFound):
		return realtime.CodedError{Code: realtime.ErrCodeNotFound, Message: "Auction not found.", Err: err}
	case errors.Is(err, auction.ErrNotLive):
		return realtime.CodedError{Code: realtime.ErrCodeAuctionClosed, Message: "This auction is not accepting bids.", Err: err}
	case errors.Is(err, auction.ErrEnded):
		return realtime.CodedError{Code: realtime.ErrCodeAuctionClosed, Message: "This auction has ended.", Err: err}
	case errors.Is(err, ErrTooLow):
		return realtime.CodedError{Code: realtime.ErrCodeBidTooLow, Message: "Your bid is below the minimum next bid.", Err: err}
	case errors.Is(err, ErrSelfBid):
		return realtime.CodedError{Code: realtime.ErrCodeSelfBid, Message: "You cannot bid on your own auction.", Err: err}
	case errors.Is(err, ErrMissingIdempotency):
		return realtime.CodedError{Code: realtime.ErrCodeInvalidMessage, Message: "Missing idempotency key.", Err: err}
	default:
		return err
	}
}

// resultLabel classifies a bid outcome for metrics.
func resultLabel(err error) string {
	switch {
	case err == nil:
		return "accepted"
	case errors.Is(err, ErrTooLow):
		return "too_low"
	case errors.Is(err, ErrSelfBid):
		return "self_bid"
	case errors.Is(err, auction.ErrNotLive), errors.Is(err, auction.ErrEnded):
		return "closed"
	case errors.Is(err, auction.ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrMissingIdempotency):
		return "invalid"
	default:
		return "error"
	}
}
