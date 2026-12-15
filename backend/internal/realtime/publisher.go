package realtime

import "context"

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
		AuctionID: auctionID,
		Seq:       outcome.Seq,
		Type:      ServerBidPlaced,
		Payload:   outcome.Event,
	}

	p.hub.PublishExcept(ctx, event, origin)
	p.bus.Publish(ctx, event)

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
