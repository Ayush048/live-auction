package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"liveauction/internal/auction"
	"liveauction/internal/bid"
	"liveauction/internal/db/gen"
	"liveauction/internal/lifecycle"
	"liveauction/internal/realtime"
	"liveauction/internal/user"
)

const (
	defaultAuctionLimit = 20
	maxAuctionLimit     = 50
	defaultBidLimit     = 50
	maxBidLimit         = 100
	snapshotBidLimit    = 20
	maxStreamAuctions   = 60
)

type handlers struct {
	log           *slog.Logger
	queries       *gen.Queries
	bids          *bid.Service
	publisher     *realtime.Publisher
	closer        *lifecycle.Closer
	sse           *realtime.SSE
	users         *user.Service
	tokens        *user.Tokens
	loginLimit    *rateLimiter
	registerLimit *rateLimiter
	bidLimit      *rateLimiter
	listingLimit  *rateLimiter
	ws            *realtime.Server
	production    bool
}

// streamAuction serves the Server-Sent Event stream for one auction.
func (h *handlers) streamAuction(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		badRequest(w, r, h.log, "malformed auction id")
		return
	}
	h.sse.ServeAuction(w, r, id, clientIP(r))
}

// streamAuctions serves one stream covering every auction on the catalogue page.
func (h *handlers) streamAuctions(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("ids")
	if raw == "" {
		badRequest(w, r, h.log, "ids query parameter is required")
		return
	}
	parts := strings.Split(raw, ",")
	if len(parts) > maxStreamAuctions {
		badRequest(w, r, h.log, "too many auction ids")
		return
	}
	ids := make([]uuid.UUID, 0, len(parts))
	for _, part := range parts {
		id, err := uuid.Parse(strings.TrimSpace(part))
		if err != nil {
			badRequest(w, r, h.log, "malformed auction id")
			return
		}
		ids = append(ids, id)
	}
	h.sse.ServeAuctions(w, r, ids, clientIP(r))
}

func parseLimit(r *http.Request, fallback, max int) (int, error) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return fallback, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 {
		return 0, errors.New("limit must be a positive integer")
	}
	return min(limit, max), nil
}

func (h *handlers) listAuctions(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r, defaultAuctionLimit, maxAuctionLimit)
	if err != nil {
		badRequest(w, r, h.log, err.Error())
		return
	}

	// Fetch one extra row to discover whether another page exists.
	params := gen.ListAuctionsParams{RowLimit: int32(limit) + 1}

	if status := r.URL.Query().Get("status"); status != "" {
		if !auction.Status(status).Valid() {
			badRequest(w, r, h.log, "unknown status filter")
			return
		}
		params.Status = &status
	}
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		createdAt, id, err := decodeCursor(cursor)
		if err != nil {
			badRequest(w, r, h.log, "malformed cursor")
			return
		}
		params.CursorCreatedAt = &createdAt
		params.CursorID = &id
	}

	rows, err := h.queries.ListAuctions(r.Context(), params)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}

	var nextCursor *string
	if len(rows) > limit {
		last := rows[limit-1].Auction
		encoded := encodeCursor(last.CreatedAt, last.ID)
		nextCursor = &encoded
		rows = rows[:limit]
	}

	summaries := make([]auctionSummary, 0, len(rows))
	for _, row := range rows {
		a := auction.FromModel(row.Auction).WithNames(row.SellerName, row.WinnerName)
		summaries = append(summaries, auctionSummary{
			AuctionState: realtime.StateFrom(a),
			ImageURL:     a.ImageURL,
			SellerName:   row.SellerName,
		})
	}

	writeJSON(w, h.log, http.StatusOK, listAuctionsResponse{
		Auctions:   summaries,
		NextCursor: nextCursor,
		ServerTime: time.Now().UTC(),
	})
}

func (h *handlers) getAuction(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		badRequest(w, r, h.log, "malformed auction id")
		return
	}

	// Closes an auction whose time has passed but which is still marked live. On a
	// host that sleeps the ticker is not running, so this is what guarantees nobody
	// ever sees a stale "live" auction.
	h.closer.CloseIfDue(r.Context(), id)

	row, err := h.queries.GetAuctionByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, r, h.log, auction.ErrNotFound)
			return
		}
		writeError(w, r, h.log, err)
		return
	}
	a := auction.FromModel(row.Auction).WithNames(row.SellerName, row.WinnerName)

	bidRows, err := h.queries.ListBidsForAuction(r.Context(), gen.ListBidsForAuctionParams{
		AuctionID: id,
		RowLimit:  snapshotBidLimit,
	})
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	recent := make([]realtime.BidSummary, 0, len(bidRows))
	for _, row := range bidRows {
		recent = append(recent, realtime.BidSummaryFrom(row.Bid, row.BidderName))
	}

	writeJSON(w, h.log, http.StatusOK, snapshotResponse{
		SnapshotPayload: realtime.SnapshotPayload{
			Auction:    realtime.StateFrom(a),
			RecentBids: recent,
			// Presence arrives with the WebSocket hub in Phase 4.
			Viewers: 0,
		},
		ImageURL:    a.ImageURL,
		Description: a.Description,
		SellerName:  a.SellerName,
		SellerID:    a.SellerID.String(),
		Seq:         a.Seq,
		ServerTime:  time.Now().UTC(),
	})
}

func (h *handlers) listBids(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		badRequest(w, r, h.log, "malformed auction id")
		return
	}
	limit, err := parseLimit(r, defaultBidLimit, maxBidLimit)
	if err != nil {
		badRequest(w, r, h.log, err.Error())
		return
	}

	rows, err := h.queries.ListBidsForAuction(r.Context(), gen.ListBidsForAuctionParams{
		AuctionID: id,
		RowLimit:  int32(limit),
	})
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	bids := make([]realtime.BidSummary, 0, len(rows))
	for _, row := range rows {
		bids = append(bids, realtime.BidSummaryFrom(row.Bid, row.BidderName))
	}

	writeJSON(w, h.log, http.StatusOK, bidListResponse{Bids: bids, ServerTime: time.Now().UTC()})
}

func (h *handlers) createAuction(w http.ResponseWriter, r *http.Request) {
	// The seller comes from the token, never from the request body.
	seller, ok := userFrom(r.Context())
	if !ok {
		unauthorized(w, r, h.log)
		return
	}

	// Listing is a rare action for a real seller, so a tight limit costs them nothing
	// and stops a script filling the catalogue with generated lots.
	if allowed, retryAfter := h.listingLimit.allow(seller.ID.String()); !allowed {
		tooManyRequests(w, r, h.log, retryAfter)
		return
	}

	var req createAuctionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		badRequest(w, r, h.log, "malformed request body")
		return
	}

	switch {
	case req.Title == "":
		badRequest(w, r, h.log, "title is required")
		return
	case req.StartPriceCents <= 0:
		badRequest(w, r, h.log, "startPriceCents must be positive")
		return
	case req.MinIncrementCents <= 0:
		badRequest(w, r, h.log, "minIncrementCents must be positive")
		return
	case req.ReservePriceCents != nil && *req.ReservePriceCents <= 0:
		badRequest(w, r, h.log, "reservePriceCents must be positive when set")
		return
	case req.StartsAt.IsZero() || req.EndsAt.IsZero():
		badRequest(w, r, h.log, "startsAt and endsAt are required")
		return
	case !req.EndsAt.After(req.StartsAt):
		badRequest(w, r, h.log, "endsAt must be after startsAt")
		return
	}

	// Status is derived rather than accepted from the client. The Phase 5 starter will
	// own scheduled -> live; until then an auction that has already begun starts live.
	status := auction.StatusScheduled
	if !req.StartsAt.After(time.Now().UTC()) {
		status = auction.StatusLive
	}

	created, err := h.queries.CreateAuction(r.Context(), gen.CreateAuctionParams{
		SellerID:          seller.ID,
		Title:             req.Title,
		Description:       req.Description,
		ImageUrl:          req.ImageURL,
		StartPriceCents:   req.StartPriceCents,
		MinIncrementCents: req.MinIncrementCents,
		ReservePriceCents: req.ReservePriceCents,
		StartsAt:          req.StartsAt.UTC(),
		EndsAt:            req.EndsAt.UTC(),
		Status:            string(status),
	})
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}

	a := auction.FromModel(created)
	writeJSON(w, h.log, http.StatusCreated, snapshotResponse{
		SnapshotPayload: realtime.SnapshotPayload{
			Auction:    realtime.StateFrom(a),
			RecentBids: []realtime.BidSummary{},
		},
		ImageURL:    a.ImageURL,
		Description: a.Description,
		// Known from the token, so the response is complete without re-reading the row.
		SellerName: seller.DisplayName,
		SellerID:   seller.ID.String(),
		Seq:        a.Seq,
		ServerTime: time.Now().UTC(),
	})
}

func (h *handlers) placeBid(w http.ResponseWriter, r *http.Request) {
	auctionID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		badRequest(w, r, h.log, "malformed auction id")
		return
	}
	bidder, ok := userFrom(r.Context())
	if !ok {
		unauthorized(w, r, h.log)
		return
	}
	if allowed, retryAfter := h.bidLimit.allow(bidder.ID.String()); !allowed {
		tooManyRequests(w, r, h.log, retryAfter)
		return
	}
	idempotencyKey := r.Header.Get("Idempotency-Key")
	if idempotencyKey == "" {
		writeError(w, r, h.log, bid.ErrMissingIdempotency)
		return
	}

	var req placeBidRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		badRequest(w, r, h.log, "malformed request body")
		return
	}

	// The display name comes from the token, so no extra query runs while the auction
	// row lock is held.
	result, err := h.bids.Place(r.Context(), bid.Params{
		AuctionID:      auctionID,
		BidderID:       bidder.ID,
		BidderName:     bidder.DisplayName,
		AmountCents:    req.AmountCents,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}

	// Published here, after PlaceBid has returned and its transaction has committed —
	// never from inside bid.Service. A broadcast from within the transaction would tell
	// every browser about a bid that a rollback then erases.
	//
	// A replay wrote nothing, so there is nothing to announce.
	if !result.Replayed {
		h.publisher.Bid(r.Context(), auctionID.String(), result.Outcome(bidder.ID), nil)

		// Anti-sniping moved the end time, so the armed timer is now wrong.
		if result.Extended {
			h.closer.Reschedule(auctionID, result.Auction.EndsAt)
		}
	}

	writeJSON(w, h.log, http.StatusCreated, placeBidResponse{
		Bid:        realtime.BidSummaryFrom(result.Bid, bidder.DisplayName),
		Auction:    realtime.StateFrom(result.Auction),
		Seq:        result.Seq,
		Extended:   result.Extended,
		Replayed:   result.Replayed,
		ServerTime: time.Now().UTC(),
	})
}
