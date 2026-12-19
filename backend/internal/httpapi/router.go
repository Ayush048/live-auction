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
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"liveauction/internal/bid"
	"liveauction/internal/db/gen"
	"liveauction/internal/lifecycle"
	"liveauction/internal/metrics"
	"liveauction/internal/realtime"
	"liveauction/internal/user"
)

// Deps are the collaborators the HTTP layer needs.
type Deps struct {
	Log            *slog.Logger
	AllowedOrigins []string
	Ping           func(context.Context) error
	Queries        *gen.Queries
	Bids           *bid.Service
	Publisher      *realtime.Publisher
	Closer         *lifecycle.Closer
	SSE            *realtime.SSE
	Users          *user.Service
	Tokens         *user.Tokens
	WS             *realtime.Server

	// Production tightens cookie flags for a cross-site frontend.
	Production bool

	// PprofEnabled exposes /debug/pprof. Off by default and never on in production.
	PprofEnabled bool

	// MetricsToken is the bearer token a scraper must present at /metrics. Empty
	// serves the endpoint openly outside production, and not at all within it.
	MetricsToken string
}

// Router constructs the HTTP handler and its middleware.
func Router(d Deps) http.Handler {
	log, origins, ping := d.Log, d.AllowedOrigins, d.Ping
	h := &handlers{
		log:        log,
		queries:    d.Queries,
		bids:       d.Bids,
		publisher:  d.Publisher,
		closer:     d.Closer,
		sse:        d.SSE,
		users:      d.Users,
		tokens:     d.Tokens,
		ws:         d.WS,
		loginLimit: newRateLimiter(10, time.Minute),
		// Per IP: creating accounts is rare, and unlimited sign-ups defeat every
		// per-user limit downstream.
		registerLimit: newRateLimiter(5, 15*time.Minute),
		bidLimit:      newRateLimiter(5, 10*time.Second),
		// Per seller: enough to list a collection in one sitting, not enough to
		// generate a catalogue.
		listingLimit: newRateLimiter(20, time.Hour),
		production:   d.Production,
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			writer := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			// Returned so a user reporting a problem can quote something findable.
			writer.Header().Set("X-Request-ID", middleware.GetReqID(r.Context()))

			next.ServeHTTP(writer, r)

			elapsed := time.Since(start)
			route := routeName(r)
			metrics.HTTPRequests.WithLabelValues(route, statusClass(writer.Status())).Inc()
			metrics.HTTPDuration.WithLabelValues(route).Observe(elapsed.Seconds())

			log.InfoContext(r.Context(), "request",
				"method", r.Method, "path", r.URL.Path, "status", writer.Status(), "duration", elapsed)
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

	r.Route("/api/auth", func(api chi.Router) {
		api.Post("/register", h.register)
		api.Post("/login", h.login)
		api.Post("/refresh", h.refresh)
		api.Post("/logout", h.logout)
	})

	r.With(h.requireAuth).Get("/api/me", h.me)
	r.With(h.requireAuth).Post("/ws/ticket", h.wsTicket)
	r.Get("/ws", h.ws.Handle)

	r.Route("/api/auctions", func(api chi.Router) {
		// Reading is public; a signed-in visitor is attached when a token is present so
		// their own bids can be marked.
		api.With(h.optionalAuth).Get("/", h.listAuctions)
		api.With(h.optionalAuth).Get("/{id}", h.getAuction)
		api.With(h.optionalAuth).Get("/{id}/bids", h.listBids)

		// EventSource cannot send an Authorization header, so streams stay public and
		// carry no per-user content. Phase 4's WebSocket handles targeted events.
		api.Get("/{id}/stream", h.streamAuction)

		api.With(h.requireAuth).Post("/", h.createAuction)
		api.With(h.requireAuth).Post("/{id}/bids", h.placeBid)
	})

	// One stream covering many auctions, for the catalogue.
	r.Get("/api/stream/auctions", h.streamAuctions)

	// A managed host exposes every route on one public ingress, so there is no private
	// network to rely on here: the token is the only thing between the outside world
	// and a description of the system's traffic and internals.
	switch {
	case d.MetricsToken != "":
		r.With(requireMetricsToken(d.MetricsToken)).Handle("/metrics", promhttp.Handler())
	case d.Production:
		log.Warn("METRICS_TOKEN is unset; /metrics will not be served")
	default:
		r.Handle("/metrics", promhttp.Handler())
	}

	if d.PprofEnabled {
		log.Warn("pprof endpoints enabled; do not run this way in production")
		r.Mount("/debug", middleware.Profiler())
	}

	return r
}

// routeName returns the route template rather than the concrete path, so that metrics
// do not explode into one series per auction id.
func routeName(r *http.Request) string {
	if ctx := chi.RouteContext(r.Context()); ctx != nil {
		if pattern := ctx.RoutePattern(); pattern != "" {
			return pattern
		}
	}
	return "unmatched"
}

func statusClass(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	default:
		return "2xx"
	}
}
