package realtime

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"liveauction/internal/metrics"
)

// maxConnectionsPerUser bounds how many sockets one account may hold open. A handful of
// tabs is normal; hundreds is someone exhausting file descriptors.
const maxConnectionsPerUser = 5

// Close codes in the private range, so the client can tell these apart from a network
// failure and avoid reconnecting into the same rejection.
const (
	closeBadTicket    = 4001
	closeTooManyConns = 4002
)

// BidRequest is a bid arriving over the socket.
//
// This interface exists so that realtime never imports the bid package: bid already
// imports realtime for the payload types, and importing back would be a cycle.
type BidRequest struct {
	AuctionID      uuid.UUID
	BidderID       uuid.UUID
	BidderName     string
	AmountCents    int64
	IdempotencyKey string
}

// BidOutcome is a committed bid, ready to publish.
type BidOutcome struct {
	Seq      int64
	BidderID uuid.UUID
	Event    BidPlacedPayload
	Replayed bool

	// PreviousWinnerID is whoever held the lead before this bid, if anyone. They get a
	// targeted outbid notice.
	PreviousWinnerID   *uuid.UUID
	PreviousPriceCents int64

	// Extended reports anti-sniping having moved the end time, carrying its own
	// sequence number so clients do not discard it as a duplicate of the bid.
	Extended       bool
	ExtendedSeq    int64
	ExtensionEvent ExtendedPayload
}

// BidPlacer places bids.
type BidPlacer interface {
	PlaceBid(ctx context.Context, req BidRequest) (BidOutcome, error)
}

// CodedError carries a client-facing code alongside the underlying error, so both the
// socket and the REST layer can report a rejection without re-deriving the mapping.
type CodedError struct {
	Code    ErrorCode
	Message string
	Err     error
}

func (e CodedError) Error() string {
	if e.Err == nil {
		return e.Message
	}
	return fmt.Sprintf("%s: %v", e.Message, e.Err)
}

func (e CodedError) Unwrap() error { return e.Err }

// Server upgrades HTTP connections and attaches them to the hub.
type Server struct {
	hub            *Hub
	source         *Source
	placer         BidPlacer
	publisher      *Publisher
	tickets        *Tickets
	allowedOrigins []string
	log            *slog.Logger
}

// NewServer builds the WebSocket endpoint.
func NewServer(hub *Hub, source *Source, placer BidPlacer, publisher *Publisher, tickets *Tickets, allowedOrigins []string, log *slog.Logger) *Server {
	return &Server{
		hub:            hub,
		source:         source,
		placer:         placer,
		publisher:      publisher,
		tickets:        tickets,
		allowedOrigins: allowedOrigins,
		log:            log,
	}
}

// Handle upgrades a request to a WebSocket and serves it until the client disconnects.
func (s *Server) Handle(w http.ResponseWriter, r *http.Request) {
	// The same-origin policy does not apply to WebSockets: any page on the internet can
	// open a socket to this endpoint and, with cookie auth, act as the signed-in user.
	// That is Cross-Site WebSocket Hijacking, and checking Origin is the defence.
	origin := r.Header.Get("Origin")
	if !slices.Contains(s.allowedOrigins, origin) {
		s.log.WarnContext(r.Context(), "rejected websocket origin", "origin", origin)
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{"*"}, // already checked above, against the real list
	})
	if err != nil {
		s.log.WarnContext(r.Context(), "websocket upgrade failed", "error", err)
		return
	}

	userID, name, ok := s.tickets.Redeem(r.URL.Query().Get("ticket"))
	if !ok {
		conn.Close(closeBadTicket, "invalid or expired ticket")
		return
	}

	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()

	if s.hub.ConnectionsFor(ctx, userID.String()) >= maxConnectionsPerUser {
		conn.Close(closeTooManyConns, "too many connections")
		return
	}

	client := &Client{
		hub:       s.hub,
		conn:      conn,
		source:    s.source,
		placer:    s.placer,
		publisher: s.publisher,
		log:       s.log,
		userID:    userID.String(),
		name:      name,
		send:      make(chan []byte, sendBuffer),
		cancel:    cancel,
	}

	select {
	case s.hub.register <- client:
	case <-ctx.Done():
		return
	}
	metrics.WSConnections.Inc()
	defer metrics.WSConnections.Dec()
	defer func() {
		// Unregister on a fresh context: ctx is already cancelled by this point.
		select {
		case s.hub.unregister <- client:
		case <-time.After(time.Second):
			s.log.Warn("timed out unregistering client", "user_id", client.userID)
		}
	}()

	go client.writePump(ctx)
	client.readPump(ctx)
}

// IssueTicket mints a ticket for an authenticated user.
func (s *Server) IssueTicket(userID uuid.UUID, name string) (string, time.Time, error) {
	return s.tickets.Issue(userID, name)
}
