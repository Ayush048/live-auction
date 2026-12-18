package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"liveauction/internal/auction"
	"liveauction/internal/metrics"
)

const (
	// Proxies close connections that look idle, so an idle stream sends a comment line
	// on this interval to keep itself alive.
	sseHeartbeat = 15 * time.Second

	// Beyond this many missed events it is cheaper to re-read the auction row than to
	// replay, and the client is far enough behind that a fresh snapshot is simpler.
	maxReplay = 100
)

// SSE serves Server-Sent Event streams.
//
// SSE is one-way, plain HTTP, and reconnects on its own, which makes it the right fit
// for the read-only majority of traffic. Interactive bidding moves to WebSocket in
// Phase 4.
type SSE struct {
	bus    Bus
	source *Source
	log    *slog.Logger
	limits *streamLimiter
}

// NewSSE builds the broker.
func NewSSE(bus Bus, source *Source, log *slog.Logger) *SSE {
	return &SSE{bus: bus, source: source, log: log, limits: newStreamLimiter(maxSSETotal, maxSSEPerIP)}
}

// admit reserves a connection slot, writing the refusal itself when there is none.
// The returned release function must be deferred by the caller.
func (s *SSE) admit(w http.ResponseWriter, r *http.Request, clientIP string) (func(), bool) {
	switch s.limits.acquire(clientIP) {
	case refusedTotal:
		// Capacity, not the client's fault: 503 with Retry-After is the honest answer.
		s.log.WarnContext(r.Context(), "sse capacity reached", "limit", maxSSETotal)
		w.Header().Set("Retry-After", "30")
		http.Error(w, "stream capacity reached, retry shortly", http.StatusServiceUnavailable)
		return nil, false
	case refusedPerIP:
		s.log.WarnContext(r.Context(), "sse per-client limit reached", "ip", clientIP, "limit", maxSSEPerIP)
		w.Header().Set("Retry-After", "10")
		http.Error(w, "too many open streams from this client", http.StatusTooManyRequests)
		return nil, false
	}
	return func() { s.limits.release(clientIP) }, true
}

// Load reports current stream occupancy.
func (s *SSE) Load() (total, clients int) { return s.limits.stats() }

// ServeAuction streams one auction: a snapshot (or a replay of what was missed),
// followed by live events.
func (s *SSE) ServeAuction(w http.ResponseWriter, r *http.Request, auctionID uuid.UUID, clientIP string) {
	flush, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	release, ok := s.admit(w, r, clientIP)
	if !ok {
		return
	}
	defer release()

	// Subscribe *before* reading the snapshot. Done the other way round, a bid that
	// commits between the read and the subscribe is never delivered and the client sits
	// on a stale price until something else happens. Events that the snapshot already
	// covers are filtered out below by sequence number.
	events, unsubscribe := s.bus.Subscribe(auctionID.String())
	defer unsubscribe()

	metrics.SSEConnections.Inc()
	defer metrics.SSEConnections.Dec()

	snapshot, seq, err := s.source.Snapshot(r.Context(), auctionID)
	if err != nil {
		if errors.Is(err, auction.ErrNotFound) {
			http.Error(w, "auction not found", http.StatusNotFound)
			return
		}
		s.log.ErrorContext(r.Context(), "sse snapshot failed", "auction_id", auctionID, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	initial, lastSeq := s.initialMessages(r, auctionID, snapshot, seq)

	writeSSEHeaders(w)
	for _, message := range initial {
		if err := writeEvent(w, message); err != nil {
			return
		}
	}
	flush.Flush()

	s.pump(r.Context(), w, flush, events, lastSeq)
}

// ServeAuctions streams live events for several auctions over one connection.
//
// The catalogue shows a dozen cards. A connection per card would blow through the
// browser's six-per-origin limit on HTTP/1.1, so they share one stream. There is no
// snapshot here: the page was server-rendered with current state, and a reconnecting
// client refetches the list rather than replaying a dozen event logs.
func (s *SSE) ServeAuctions(w http.ResponseWriter, r *http.Request, auctionIDs []uuid.UUID, clientIP string) {
	flush, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	release, ok := s.admit(w, r, clientIP)
	if !ok {
		return
	}
	defer release()

	ids := make([]string, 0, len(auctionIDs))
	for _, id := range auctionIDs {
		ids = append(ids, id.String())
	}
	events, unsubscribe := s.bus.Subscribe(ids...)
	defer unsubscribe()

	metrics.SSEConnections.Inc()
	defer metrics.SSEConnections.Dec()

	writeSSEHeaders(w)
	flush.Flush()

	s.pump(r.Context(), w, flush, events, 0)
}

// pump forwards events until the client disconnects, with a heartbeat in between.
//
// perAuctionSeq tracks the last sequence number delivered for each auction so that
// anything already covered by the snapshot is skipped.
func (s *SSE) pump(ctx context.Context, w io.Writer, flush http.Flusher, events <-chan Event, startSeq int64) {
	ticker := time.NewTicker(sseHeartbeat)
	defer ticker.Stop()

	delivered := make(map[string]int64)

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			// A comment line. Clients ignore it; proxies see traffic.
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flush.Flush()

		case event, open := <-events:
			if !open {
				return
			}
			floor, seen := delivered[event.AuctionID]
			if !seen {
				floor = startSeq
			}
			if event.Seq <= floor {
				continue
			}
			delivered[event.AuctionID] = event.Seq

			message := ServerMessage{
				Type:       event.Type,
				AuctionID:  event.AuctionID,
				Seq:        event.Seq,
				ServerTime: time.Now().UTC(),
				Payload:    event.Payload,
			}
			if err := writeEvent(w, message); err != nil {
				return
			}
			flush.Flush()
			if !event.PublishedAt.IsZero() {
				metrics.BroadcastLatency.WithLabelValues("sse").Observe(time.Since(event.PublishedAt).Seconds())
			}
		}
	}
}

// initialMessages decides whether a connecting client gets a replay or a full snapshot.
func (s *SSE) initialMessages(r *http.Request, auctionID uuid.UUID, snapshot SnapshotPayload, seq int64) ([]ServerMessage, int64) {
	full := []ServerMessage{NewServerMessage(ServerSnapshot, auctionID.String(), seq, snapshot)}

	lastSeq := lastEventID(r)
	if lastSeq <= 0 || lastSeq > seq {
		return full, seq
	}

	// Ask for one more than the cap so that "too far behind" is distinguishable from
	// "exactly at the cap".
	replay, err := s.source.EventsSince(r.Context(), auctionID, lastSeq, maxReplay+1)
	if err != nil {
		s.log.WarnContext(r.Context(), "sse replay failed, sending snapshot", "auction_id", auctionID, "error", err)
		return full, seq
	}
	if len(replay) == 0 || len(replay) > maxReplay {
		return full, seq
	}
	return replay, replay[len(replay)-1].Seq
}

// lastEventID reads the client's position from the standard SSE header, falling back to
// a query parameter so the stream can also be resumed by hand.
func lastEventID(r *http.Request) int64 {
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = r.URL.Query().Get("lastSeq")
	}
	if raw == "" {
		return 0
	}
	parsed, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}

func writeSSEHeaders(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("Connection", "keep-alive")
	// Tells nginx and friends not to buffer the response, which would make the stream
	// look dead until some unrelated amount of output accumulated.
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
}

func writeEvent(w io.Writer, message ServerMessage) error {
	body, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", message.Seq, message.Type, body)
	return err
}
