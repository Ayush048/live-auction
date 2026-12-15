package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

const (
	// sendBuffer is how far a client may fall behind before it is dropped.
	sendBuffer = 64

	pingInterval = 30 * time.Second
	pongTimeout  = 10 * time.Second
	writeTimeout = 10 * time.Second

	// Generous for a bid message; small enough that a malicious client cannot make the
	// server allocate.
	readLimit = 32 * 1024
)

// Client is one browser connection.
type Client struct {
	hub       *Hub
	conn      *websocket.Conn
	source    *Source
	placer    BidPlacer
	publisher *Publisher
	log       *slog.Logger

	userID string
	name   string

	send      chan []byte
	cancel    context.CancelFunc
	closeOnce sync.Once
}

// trySend queues a message without ever blocking.
//
// This is the single most important line in the package. The hub runs one goroutine for
// every client on the site, so blocking here to wait for a slow connection would freeze
// delivery for everybody. A client that cannot keep up is dropped and reconnects, at
// which point it resyncs from its last sequence number.
func (c *Client) trySend(message []byte) bool {
	select {
	case c.send <- message:
		return true
	default:
		return false
	}
}

// close tears the connection down exactly once.
func (c *Client) close() {
	c.closeOnce.Do(func() { c.cancel() })
}

// readPump handles inbound frames until the client goes away.
func (c *Client) readPump(ctx context.Context) {
	defer c.close()

	c.conn.SetReadLimit(readLimit)

	for {
		_, data, err := c.conn.Read(ctx)
		if err != nil {
			return
		}

		messageType, payload, err := DecodeClientMessage(data)
		if err != nil {
			c.sendError(ErrCodeInvalidMessage, "Could not read that message.")
			// One bad frame is not worth closing a connection over.
			continue
		}

		switch messageType {
		case ClientSubscribe:
			c.handleSubscribe(ctx, payload.(SubscribePayload))
		case ClientUnsubscribe:
			c.hub.unsubscribe <- membership{client: c, auctionID: payload.(UnsubscribePayload).AuctionID}
		case ClientPlaceBid:
			c.handlePlaceBid(ctx, payload.(PlaceBidPayload))
		case ClientPing:
			c.trySend(mustEncode(ServerMessage{Type: "pong", ServerTime: time.Now().UTC()}))
		}
	}
}

// writePump drains the send queue and keeps the connection alive.
func (c *Client) writePump(ctx context.Context) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	defer c.conn.CloseNow()

	for {
		select {
		case <-ctx.Done():
			return

		case message, open := <-c.send:
			if !open {
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.conn.Write(writeCtx, websocket.MessageText, message)
			cancel()
			if err != nil {
				c.close()
				return
			}

		case <-ticker.C:
			// A browser that has gone away without closing cleanly is only detectable
			// by a ping that never comes back.
			pingCtx, cancel := context.WithTimeout(ctx, pongTimeout)
			err := c.conn.Ping(pingCtx)
			cancel()
			if err != nil {
				c.close()
				return
			}
		}
	}
}

// handleSubscribe sends the client a starting point and then joins it to the room.
//
// The snapshot is queued *before* joining so that it can never arrive after an event it
// predates, which would leave the client applying a stale base state. The cost is a tiny
// window in which a committing bid is missed; the client sees the resulting sequence gap
// on the next event and asks for a fresh snapshot.
func (c *Client) handleSubscribe(ctx context.Context, payload SubscribePayload) {
	auctionID, err := uuid.Parse(payload.AuctionID)
	if err != nil {
		c.sendError(ErrCodeInvalidMessage, "Unknown auction.")
		return
	}

	snapshot, seq, err := c.source.Snapshot(ctx, auctionID)
	if err != nil {
		c.sendError(ErrCodeNotFound, "Auction not found.")
		return
	}

	messages := []ServerMessage{NewServerMessage(ServerSnapshot, payload.AuctionID, seq, snapshot)}

	// Close enough to catch up: replay exactly what was missed instead.
	if payload.LastSeq > 0 && payload.LastSeq <= seq {
		replay, err := c.source.EventsSince(ctx, auctionID, payload.LastSeq, maxReplay+1)
		if err == nil && len(replay) > 0 && len(replay) <= maxReplay {
			messages = replay
		}
	}

	for _, message := range messages {
		encoded, err := encode(message)
		if err != nil {
			continue
		}
		if !c.trySend(encoded) {
			c.close()
			return
		}
	}

	select {
	case c.hub.subscribe <- membership{client: c, auctionID: payload.AuctionID}:
	case <-ctx.Done():
	}
}

// handlePlaceBid places a bid and publishes the result.
func (c *Client) handlePlaceBid(ctx context.Context, payload PlaceBidPayload) {
	auctionID, err := uuid.Parse(payload.AuctionID)
	if err != nil {
		c.sendError(ErrCodeInvalidMessage, "Unknown auction.")
		return
	}
	bidderID, err := uuid.Parse(c.userID)
	if err != nil {
		c.sendError(ErrCodeUnauthorized, "Sign in to bid.")
		return
	}

	outcome, err := c.placer.PlaceBid(ctx, BidRequest{
		AuctionID:      auctionID,
		BidderID:       bidderID,
		BidderName:     c.name,
		AmountCents:    payload.AmountCents,
		IdempotencyKey: payload.IdempotencyKey,
	})
	if err != nil {
		var coded CodedError
		if errors.As(err, &coded) {
			c.sendError(coded.Code, coded.Message)
			return
		}
		c.log.ErrorContext(ctx, "place bid over websocket", "error", err)
		c.sendError(ErrCodeInternal, "Could not place that bid.")
		return
	}

	// Published only after PlaceBid has returned, which means its transaction has
	// committed. Announcing from inside would broadcast a bid a rollback then erases.
	if !outcome.Replayed {
		c.publisher.Bid(ctx, payload.AuctionID, outcome, c)
	}

	// The bidder's own confirmation carries the idempotency key, so their client can
	// reconcile the optimistic bid it already drew. Other clients never see the key.
	confirmation := outcome.Event
	confirmation.IdempotencyKey = payload.IdempotencyKey
	c.trySend(mustEncode(NewServerMessage(ServerBidPlaced, payload.AuctionID, outcome.Seq, confirmation)))
}

func (c *Client) sendError(code ErrorCode, message string) {
	c.trySend(mustEncode(ServerMessage{
		Type:       ServerError,
		ServerTime: time.Now().UTC(),
		Payload:    ErrorPayload{Code: code, Message: message},
	}))
}

func encode(message ServerMessage) ([]byte, error) {
	encoded, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode message: %w", err)
	}
	return encoded, nil
}

// mustEncode is for payloads built entirely from our own types, where a marshal failure
// would be a programming error rather than bad input.
func mustEncode(message ServerMessage) []byte {
	encoded, err := encode(message)
	if err != nil {
		return []byte(`{"type":"error","payload":{"code":"internal","message":"encoding failed"}}`)
	}
	return encoded
}
