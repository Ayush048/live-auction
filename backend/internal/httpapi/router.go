// Package httpapi serves the auction API's HTTP endpoints.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"liveauction/internal/bid"
	"liveauction/internal/db/gen"
	"liveauction/internal/realtime"
)

// Deps are the collaborators the HTTP layer needs.
type Deps struct {
	Log            *slog.Logger
	AllowedOrigins []string
	Ping           func(context.Context) error
	Queries        *gen.Queries
	Bids           *bid.Service
	Bus            realtime.Bus
	SSE            *realtime.SSE

	// PprofEnabled exposes /debug/pprof. Off by default and never on in production.
	PprofEnabled bool

	// DebugUserID is the fallback bidder until Phase 3 adds authentication.
	DebugUserID uuid.UUID
}

// Router constructs the HTTP handler and its middleware.
func Router(d Deps) http.Handler {
	log, origins, ping := d.Log, d.AllowedOrigins, d.Ping
	h := &handlers{
		log:         log,
		queries:     d.Queries,
		bids:        d.Bids,
		bus:         d.Bus,
		sse:         d.SSE,
		debugUserID: d.DebugUserID,
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			writer := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(writer, r)
			log.Info("request", "request_id", middleware.GetReqID(r.Context()), "method", r.Method, "path", r.URL.Path, "status", writer.Status(), "duration", time.Since(start))
		})
	})
	r.Use(middleware.Recoverer)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Origin")
			if origin := r.Header.Get("Origin"); slices.Contains(origins, origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
					w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key")
					w.Header().Set("Access-Control-Max-Age", "600")
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	status := func(w http.ResponseWriter, code int, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		if err := json.NewEncoder(w).Encode(map[string]string{"status": message}); err != nil {
			log.Warn("write health response", "error", err)
		}
	}
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) { status(w, 200, "ok") })
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := ping(ctx); err != nil {
			log.WarnContext(ctx, "readiness check failed", "error", err)
			status(w, 503, "unavailable")
			return
		}
		status(w, 200, "ok")
	})

	r.Route("/api/auctions", func(api chi.Router) {
		api.Get("/", h.listAuctions)
		api.Post("/", h.createAuction)
		api.Get("/{id}", h.getAuction)
		api.Get("/{id}/bids", h.listBids)
		api.Post("/{id}/bids", h.placeBid)
		api.Get("/{id}/stream", h.streamAuction)
	})

	// One stream covering many auctions, for the catalogue.
	r.Get("/api/stream/auctions", h.streamAuctions)

	if d.PprofEnabled {
		log.Warn("pprof endpoints enabled; do not run this way in production")
		r.Mount("/debug", middleware.Profiler())
	}

	return r
}
