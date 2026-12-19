package httpapi

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// contextKey is unexported so that nothing outside this package can read or write the
// authenticated user, and so it cannot collide with a key set by another package.
type contextKey struct{ name string }

var userContextKey = contextKey{"user"}

// authUser is the identity of the caller.
type authUser struct {
	ID          uuid.UUID
	DisplayName string
}

// userFrom returns the authenticated caller, if there is one.
func userFrom(ctx context.Context) (authUser, bool) {
	account, ok := ctx.Value(userContextKey).(authUser)
	return account, ok
}

func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// requireMetricsToken gates the Prometheus endpoint on a shared bearer token.
//
// The comparison is constant time: a scraper's token is fixed and long-lived, so a
// byte-at-a-time comparison would leak it to anyone patient enough to measure.
func requireMetricsToken(token string) func(http.Handler) http.Handler {
	want := []byte(token)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(bearerToken(r)), want) != 1 {
				// 404 rather than 401: an unauthenticated caller learns nothing about
				// whether metrics are served here at all.
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// requireAuth rejects unauthenticated requests.
func (h *handlers) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, name, err := h.tokens.Verify(bearerToken(r))
		if err != nil {
			unauthorized(w, r, h.log)
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, authUser{ID: id, DisplayName: name})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// optionalAuth attaches the caller when a valid token is present and otherwise proceeds
// anonymously. Used on read routes so a signed-in visitor can be shown their own bids.
func (h *handlers) optionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		id, name, err := h.tokens.Verify(token)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, authUser{ID: id, DisplayName: name})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// rateLimiter is a token bucket keyed by user id or client IP.
type rateLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*bucket
	capacity float64
	// refill is tokens added per second.
	refill float64
	// sweepEvery bounds how often idle buckets are evicted, so the map cannot grow
	// without bound on a long-running process.
	sweepEvery int
	calls      int
}

type bucket struct {
	tokens float64
	seen   time.Time
}

func newRateLimiter(capacity int, per time.Duration) *rateLimiter {
	return &rateLimiter{
		buckets:    make(map[string]*bucket),
		capacity:   float64(capacity),
		refill:     float64(capacity) / per.Seconds(),
		sweepEvery: 1000,
	}
}

// allow reports whether the key may proceed, and if not, how long to wait.
func (l *rateLimiter) allow(key string) (bool, time.Duration) {
	now := time.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.calls++
	if l.calls%l.sweepEvery == 0 {
		for k, b := range l.buckets {
			if now.Sub(b.seen) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
	}

	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.capacity, seen: now}
		l.buckets[key] = b
	} else {
		b.tokens = min(l.capacity, b.tokens+now.Sub(b.seen).Seconds()*l.refill)
		b.seen = now
	}

	if b.tokens < 1 {
		return false, time.Duration((1-b.tokens)/l.refill*float64(time.Second)) + time.Second
	}
	b.tokens--
	return true, 0
}
