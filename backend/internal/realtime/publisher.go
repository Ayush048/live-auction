package realtime

import (
	"context"
	"time"
)

// Publisher fans a committed change out to every transport.
//
// Both halves matter: a bid placed over the WebSocket still has to reach anonymous
// viewers watching the SSE stream, and a bid placed over REST still has to reach
// connected sockets. Routing everything through here is what keeps the two in step.
type Publisher struct {
	hub *Hub
	bus Bus
}

// NewPublisher wires the hub and the SSE bus together.
func NewPublisher(hub *Hub, bus Bus) *Publisher {
	return &Publisher{hub: hub, bus: bus}
}

// Bid announces a committed bid.
//
// Call this only after the transaction has committed. `origin` is the socket that
// placed the bid, if any: it is skipped on the broadcast because it receives a
// personalised copy carrying its idempotency key.
func (p *Publisher) Bid(ctx context.Context, auctionID string, outcome BidOutcome, origin *Client) {
	event := Event{
		AuctionID:   auctionID,
		Seq:         outcome.Seq,
		Type:        ServerBidPlaced,
		Payload:     outcome.Event,
		PublishedAt: time.Now(),
	}

	p.hub.PublishExcept(ctx, event, origin)
	p.bus.Publish(ctx, event)

	// A bid in the final seconds pushes the end time out. Everyone needs to see the
	// clock move, including the bidder, so this one is not skipped.
	if outcome.Extended {
		extension := Event{
			AuctionID:   auctionID,
			Seq:         outcome.ExtendedSeq,
			Type:        ServerExtended,
			Payload:     outcome.ExtensionEvent,
			PublishedAt: time.Now(),
		}
		p.hub.Publish(ctx, extension)
		p.bus.Publish(ctx, extension)
	}

	// Sent only to the user who just lost the lead; broadcasting it would tell the
	// whole room who is losing.
	if outcome.PreviousWinnerID != nil && *outcome.PreviousWinnerID != outcome.BidderID {
		p.hub.SendToUser(ctx, outcome.PreviousWinnerID.String(), Event{
			AuctionID: auctionID,
			Seq:       outcome.Seq,
			Type:      ServerOutbid,
			Payload: OutbidPayload{
				YourBidCents:      outcome.PreviousPriceCents,
				CurrentPriceCents: outcome.Event.AmountCents,
				MinNextBidCents:   outcome.Event.MinNextBidCents,
			},
		})
	}
}

// Lifecycle announces a status change such as an auction starting or ending.
//
// Call it only after the transaction has committed.
func (p *Publisher) Lifecycle(ctx context.Context, auctionID string, seq int64, kind ServerMessageType, payload any) {
	event := Event{AuctionID: auctionID, Seq: seq, Type: kind, Payload: payload, PublishedAt: time.Now()}
	p.hub.Publish(ctx, event)
	p.bus.Publish(ctx, event)
}
