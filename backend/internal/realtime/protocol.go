// Package realtime defines the wire protocol shared by the WebSocket hub and the SSE
// broker, along with the transports themselves.
//
// This file is the Go half of the protocol. The TypeScript half lives in
// frontend/lib/types/protocol.ts and MUST be kept in sync with it.
//
// Conventions:
//   - JSON field names are camelCase.
//   - Money is int64 cents, always named *Cents.
//   - Timestamps are time.Time, marshalled as RFC3339.
//   - Every server message carries Seq, a per-auction monotonic counter used by clients
//     to discard stale events and detect gaps. See docs/ARCHITECTURE.md §5.
package realtime

import (
	"encoding/json"
	"fmt"
	"time"
)

// ---------------------------------------------------------------------------
// Client -> server
// ---------------------------------------------------------------------------

// ClientMessageType enumerates messages a browser may send over the WebSocket.
type ClientMessageType string

const (
	ClientSubscribe   ClientMessageType = "subscribe"
	ClientUnsubscribe ClientMessageType = "unsubscribe"
	ClientPlaceBid    ClientMessageType = "place_bid"
	ClientPing        ClientMessageType = "ping"
)

// ClientEnvelope is the first-pass decode of an inbound message. Payload is decoded into
// the concrete type selected by Type.
type ClientEnvelope struct {
	Type    ClientMessageType `json:"type"`
	Payload json.RawMessage   `json:"payload,omitempty"`
}

// SubscribePayload asks to receive events for an auction.
//
// LastSeq is the highest sequence number the client has already applied. Zero means the
// client has no state and wants a full snapshot. A non-zero value asks the server to replay
// auction_events with seq > LastSeq, falling back to a full snapshot if the client is too
// far behind for replay to be cheap.
type SubscribePayload struct {
	AuctionID string `json:"auctionId"`
	LastSeq   int64  `json:"lastSeq,omitempty"`
}

// UnsubscribePayload stops the flow of events for an auction.
type UnsubscribePayload struct {
	AuctionID string `json:"auctionId"`
}

// PlaceBidPayload submits a bid.
//
// IdempotencyKey is a client-generated UUID. A unique index on
// (auction_id, idempotency_key) makes a retry after a network blip return the original
// result instead of placing a second bid. The key is echoed back on the resulting
// BidPlacedPayload so the client can reconcile its optimistic update.
type PlaceBidPayload struct {
	AuctionID      string `json:"auctionId"`
	AmountCents    int64  `json:"amountCents"`
	IdempotencyKey string `json:"idempotencyKey"`
}

// DecodeClientMessage parses an inbound frame into its concrete payload type. The returned
// value is one of SubscribePayload, UnsubscribePayload, PlaceBidPayload, or nil for a ping.
func DecodeClientMessage(data []byte) (ClientMessageType, any, error) {
	var env ClientEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return "", nil, fmt.Errorf("decode envelope: %w", err)
	}

	switch env.Type {
	case ClientSubscribe:
		var p SubscribePayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return env.Type, nil, fmt.Errorf("decode subscribe: %w", err)
		}
		return env.Type, p, nil

	case ClientUnsubscribe:
		var p UnsubscribePayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return env.Type, nil, fmt.Errorf("decode unsubscribe: %w", err)
		}
		return env.Type, p, nil

	case ClientPlaceBid:
		var p PlaceBidPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return env.Type, nil, fmt.Errorf("decode place_bid: %w", err)
		}
		return env.Type, p, nil

	case ClientPing:
		return env.Type, nil, nil

	default:
		return env.Type, nil, fmt.Errorf("unknown client message type %q", env.Type)
	}
}

// ---------------------------------------------------------------------------
// Server -> client
// ---------------------------------------------------------------------------

// ServerMessageType enumerates messages the server pushes to browsers. The same set is
// used for both WebSocket frames and SSE event names.
type ServerMessageType string

const (
	ServerSnapshot  ServerMessageType = "snapshot"
	ServerStarted   ServerMessageType = "started"
	ServerBidPlaced ServerMessageType = "bid_placed"
	ServerOutbid    ServerMessageType = "outbid"
	ServerExtended  ServerMessageType = "extended"
	ServerEnded     ServerMessageType = "ended"
	ServerPresence  ServerMessageType = "presence"
	ServerError     ServerMessageType = "error"
)

// ServerMessage is the envelope for everything pushed to a client.
//
// Seq is the per-auction sequence number. Clients MUST discard any message whose Seq is
// less than or equal to the highest they have already applied, and MUST request a fresh
// snapshot when they observe a gap.
//
// ServerTime is included on every message so the client can maintain a clock offset and
// render countdowns against server time rather than the local clock.
type ServerMessage struct {
	Type       ServerMessageType `json:"type"`
	AuctionID  string            `json:"auctionId"`
	Seq        int64             `json:"seq"`
	ServerTime time.Time         `json:"serverTime"`
	Payload    any               `json:"payload"`
}

// AuctionStatus is the auction lifecycle state. Transitions only move forward.
type AuctionStatus string

const (
	StatusDraft       AuctionStatus = "draft"
	StatusScheduled   AuctionStatus = "scheduled"
	StatusLive        AuctionStatus = "live"
	StatusEndedSold   AuctionStatus = "ended_sold"
	StatusEndedUnsold AuctionStatus = "ended_unsold"
	StatusCancelled   AuctionStatus = "cancelled"
)

// AuctionState is the full current state of an auction, sent in a snapshot.
type AuctionState struct {
	ID                string        `json:"id"`
	Title             string        `json:"title"`
	Status            AuctionStatus `json:"status"`
	CurrentPriceCents int64         `json:"currentPriceCents"`
	MinIncrementCents int64         `json:"minIncrementCents"`
	MinNextBidCents   int64         `json:"minNextBidCents"`
	BidCount          int32         `json:"bidCount"`
	CurrentWinnerID   *string       `json:"currentWinnerId,omitempty"`
	CurrentWinnerName *string       `json:"currentWinnerName,omitempty"`
	StartsAt          time.Time     `json:"startsAt"`
	EndsAt            time.Time     `json:"endsAt"`
}

// BidSummary is a single bid as shown in the bid feed. BidderName is a display name; bidder
// IDs are not exposed to other users.
type BidSummary struct {
	ID          string    `json:"id"`
	BidderName  string    `json:"bidderName"`
	AmountCents int64     `json:"amountCents"`
	CreatedAt   time.Time `json:"createdAt"`
}

// SnapshotPayload is the complete state a client needs to render an auction. Sent on
// subscribe, and again whenever the client falls too far behind to replay.
type SnapshotPayload struct {
	Auction    AuctionState `json:"auction"`
	RecentBids []BidSummary `json:"recentBids"`
	Viewers    int32        `json:"viewers"`
}

// BidPlacedPayload is broadcast to every subscriber of an auction after a bid commits.
//
// EndsAt is included because anti-sniping may have extended it in the same transaction.
// IdempotencyKey lets the bidder's own client reconcile its optimistic update; other
// clients ignore it.
type BidPlacedPayload struct {
	BidID           string    `json:"bidId"`
	BidderName      string    `json:"bidderName"`
	AmountCents     int64     `json:"amountCents"`
	BidCount        int32     `json:"bidCount"`
	MinNextBidCents int64     `json:"minNextBidCents"`
	EndsAt          time.Time `json:"endsAt"`
	CreatedAt       time.Time `json:"createdAt"`
	IdempotencyKey  string    `json:"idempotencyKey,omitempty"`
}

// OutbidPayload is sent only to the user who was just displaced as the highest bidder.
type OutbidPayload struct {
	YourBidCents      int64 `json:"yourBidCents"`
	CurrentPriceCents int64 `json:"currentPriceCents"`
	MinNextBidCents   int64 `json:"minNextBidCents"`
}

// ExtendedPayload is broadcast when anti-sniping pushes the end time out.
type ExtendedPayload struct {
	EndsAt         time.Time `json:"endsAt"`
	ExtendedBySecs int32     `json:"extendedBySecs"`
}

// EndedPayload is the terminal event for an auction.
//
// ReserveMet is false when the auction closed without reaching its reserve price, in which
// case there is no winner even though bids exist.
type EndedPayload struct {
	Status          AuctionStatus `json:"status"`
	FinalPriceCents int64         `json:"finalPriceCents"`
	WinnerName      *string       `json:"winnerName,omitempty"`
	ReserveMet      bool          `json:"reserveMet"`
	EndedAt         time.Time     `json:"endedAt"`
}

// PresencePayload reports how many clients are currently subscribed to an auction.
type PresencePayload struct {
	Viewers int32 `json:"viewers"`
}

// ErrorCode identifies a failure in a way the client can branch on. The human-readable
// Message is for display; clients must switch on Code, never on message text.
type ErrorCode string

const (
	ErrCodeUnauthorized   ErrorCode = "unauthorized"
	ErrCodeNotFound       ErrorCode = "not_found"
	ErrCodeAuctionClosed  ErrorCode = "auction_closed"
	ErrCodeBidTooLow      ErrorCode = "bid_too_low"
	ErrCodeSelfBid        ErrorCode = "self_bid"
	ErrCodeRateLimited    ErrorCode = "rate_limited"
	ErrCodeInvalidMessage ErrorCode = "invalid_message"
	ErrCodeInternal       ErrorCode = "internal"
)

// ErrorPayload describes a rejected operation. RequestID correlates the failure with
// server logs.
type ErrorPayload struct {
	Code      ErrorCode `json:"code"`
	Message   string    `json:"message"`
	RequestID string    `json:"requestId,omitempty"`
}

// NewServerMessage builds an envelope with ServerTime already stamped.
func NewServerMessage(t ServerMessageType, auctionID string, seq int64, payload any) ServerMessage {
	return ServerMessage{
		Type:       t,
		AuctionID:  auctionID,
		Seq:        seq,
		ServerTime: time.Now().UTC(),
		Payload:    payload,
	}
}
