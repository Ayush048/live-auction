package httpapi

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"liveauction/internal/realtime"
)

// auctionSummary is a catalogue entry: the shared auction state plus the few fields
// only the REST surface needs.
type auctionSummary struct {
	realtime.AuctionState
	ImageURL   *string `json:"imageUrl,omitempty"`
	SellerName string  `json:"sellerName"`
}

// listAuctionsResponse is a page of the catalogue. NextCursor is null on the last page.
type listAuctionsResponse struct {
	Auctions   []auctionSummary `json:"auctions"`
	NextCursor *string          `json:"nextCursor"`
	ServerTime time.Time        `json:"serverTime"`
}

// snapshotResponse is the full state of one auction.
//
// It embeds realtime.SnapshotPayload so that Phase 2 can push the identical shape over
// SSE without the client needing a second representation.
type snapshotResponse struct {
	realtime.SnapshotPayload
	ImageURL    *string `json:"imageUrl,omitempty"`
	Description string  `json:"description"`
	SellerName  string  `json:"sellerName"`
	// Exposed so the client can tell the seller they cannot bid before they try.
	// Display names are not unique, so the comparison has to be on the id.
	SellerID   string    `json:"sellerId"`
	Seq        int64     `json:"seq"`
	ServerTime time.Time `json:"serverTime"`
}

// bidListResponse is the bid history for one auction, newest first.
type bidListResponse struct {
	Bids       []realtime.BidSummary `json:"bids"`
	ServerTime time.Time             `json:"serverTime"`
}

// placeBidResponse reports the outcome of a bid.
//
// Replayed is true when the Idempotency-Key matched an earlier bid, meaning this
// request changed nothing and is returning the original result.
type placeBidResponse struct {
	Bid        realtime.BidSummary   `json:"bid"`
	Auction    realtime.AuctionState `json:"auction"`
	Seq        int64                 `json:"seq"`
	Extended   bool                  `json:"extended"`
	Replayed   bool                  `json:"replayed"`
	ServerTime time.Time             `json:"serverTime"`
}

// createAuctionRequest is the body of POST /api/auctions.
type createAuctionRequest struct {
	Title             string    `json:"title"`
	Description       string    `json:"description"`
	ImageURL          *string   `json:"imageUrl"`
	StartPriceCents   int64     `json:"startPriceCents"`
	MinIncrementCents int64     `json:"minIncrementCents"`
	ReservePriceCents *int64    `json:"reservePriceCents"`
	StartsAt          time.Time `json:"startsAt"`
	EndsAt            time.Time `json:"endsAt"`
}

// placeBidRequest is the body of POST /api/auctions/{id}/bids.
type placeBidRequest struct {
	AmountCents int64 `json:"amountCents"`
}

// encodeCursor packs the sort key of the last row on a page.
//
// Keyset pagination on (created_at, id) rather than OFFSET: it stays correct when rows
// are inserted while a user pages through, and it does not get slower further in.
func encodeCursor(createdAt time.Time, id uuid.UUID) string {
	raw := createdAt.UTC().Format(time.RFC3339Nano) + "|" + id.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(cursor string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("decode cursor: %w", err)
	}
	createdAt, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, uuid.Nil, fmt.Errorf("malformed cursor")
	}
	at, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("cursor timestamp: %w", err)
	}
	parsedID, err := uuid.Parse(id)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("cursor id: %w", err)
	}
	return at, parsedID, nil
}
