package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"liveauction/internal/auction"
	"liveauction/internal/db/gen"
)

// snapshotBidLimit is how much bid history a fresh snapshot carries.
const snapshotBidLimit = 20

// Source reads the state that clients need: full snapshots, and replays of what a
// reconnecting client missed. Shared by SSE here and by the WebSocket hub in Phase 4.
type Source struct {
	queries *gen.Queries
}

// NewSource builds a Source over the given queries.
func NewSource(queries *gen.Queries) *Source {
	return &Source{queries: queries}
}

// Snapshot returns the complete current state of an auction and its sequence number.
func (s *Source) Snapshot(ctx context.Context, auctionID uuid.UUID) (SnapshotPayload, int64, error) {
	row, err := s.queries.GetAuctionByID(ctx, auctionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SnapshotPayload{}, 0, auction.ErrNotFound
		}
		return SnapshotPayload{}, 0, fmt.Errorf("load auction: %w", err)
	}
	current := auction.FromModel(row.Auction).WithNames(row.SellerName, row.WinnerName)

	bidRows, err := s.queries.ListBidsForAuction(ctx, gen.ListBidsForAuctionParams{
		AuctionID: auctionID,
		RowLimit:  snapshotBidLimit,
	})
	if err != nil {
		return SnapshotPayload{}, 0, fmt.Errorf("load bids: %w", err)
	}

	recent := make([]BidSummary, 0, len(bidRows))
	for _, bidRow := range bidRows {
		recent = append(recent, BidSummaryFrom(bidRow.Bid, bidRow.BidderName))
	}

	return SnapshotPayload{
		Auction:    StateFrom(current),
		RecentBids: recent,
		// Presence needs the WebSocket hub, which arrives in Phase 4.
		Viewers: 0,
	}, current.Seq, nil
}

// EventsSince replays the events a reconnecting client missed, oldest first.
//
// The payloads are returned exactly as they were stored, so a replayed event is
// byte-identical to the one that was broadcast live.
func (s *Source) EventsSince(ctx context.Context, auctionID uuid.UUID, sinceSeq int64, limit int32) ([]ServerMessage, error) {
	rows, err := s.queries.GetEventsSince(ctx, gen.GetEventsSinceParams{
		AuctionID: auctionID,
		SinceSeq:  sinceSeq,
		RowLimit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("load events: %w", err)
	}

	now := time.Now().UTC()
	messages := make([]ServerMessage, 0, len(rows))
	for _, row := range rows {
		messages = append(messages, ServerMessage{
			Type:       ServerMessageType(row.Type),
			AuctionID:  auctionID.String(),
			Seq:        row.Seq,
			ServerTime: now,
			Payload:    json.RawMessage(row.Payload),
		})
	}
	return messages, nil
}

// StateFrom converts the domain model into the shape sent over the wire.
func StateFrom(a auction.Auction) AuctionState {
	state := AuctionState{
		ID:                a.ID.String(),
		Title:             a.Title,
		Status:            AuctionStatus(a.Status),
		CurrentPriceCents: a.CurrentPriceCents,
		MinIncrementCents: a.MinIncrementCents,
		MinNextBidCents:   auction.MinNextBid(a),
		BidCount:          a.BidCount,
		CurrentWinnerName: a.WinnerName,
		StartsAt:          a.StartsAt,
		EndsAt:            a.EndsAt,
	}
	if a.CurrentWinnerID != nil {
		id := a.CurrentWinnerID.String()
		state.CurrentWinnerID = &id
	}
	return state
}

// BidSummaryFrom converts a bid row into the shape sent over the wire.
func BidSummaryFrom(b gen.Bid, bidderName string) BidSummary {
	return BidSummary{
		ID:          b.ID.String(),
		BidderName:  bidderName,
		AmountCents: b.AmountCents,
		CreatedAt:   b.CreatedAt,
	}
}
