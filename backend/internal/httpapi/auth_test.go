package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRefreshCookieAttributes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		production  bool
		sameSite    http.SameSite
		secure      bool
		partitioned bool
	}{
		// Cross-site in production, so the cookie needs None+Secure, and Partitioned to
		// survive third-party cookie blocking.
		{name: "production", production: true, sameSite: http.SameSiteNoneMode, secure: true, partitioned: true},
		// Both sides are localhost in development, where Secure would stop it working.
		{name: "development", production: false, sameSite: http.SameSiteLaxMode, secure: false, partitioned: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := &handlers{production: tc.production}

			for _, set := range []struct {
				name  string
				apply func(w http.ResponseWriter)
			}{
				{"set", func(w http.ResponseWriter) { h.setRefreshCookie(w, "token", time.Now().Add(time.Hour)) }},
				{"clear", h.clearRefreshCookie},
			} {
				rec := httptest.NewRecorder()
				set.apply(rec)

				cookies := (&http.Response{Header: rec.Header()}).Cookies()
				if len(cookies) != 1 {
					t.Fatalf("%s: got %d cookies, want 1", set.name, len(cookies))
				}
				got := cookies[0]
				if got.Name != refreshCookieName || got.Path != refreshCookiePath || !got.HttpOnly {
					t.Errorf("%s: got %+v, want HttpOnly %s scoped to %s", set.name, got, refreshCookieName, refreshCookiePath)
				}
				if got.SameSite != tc.sameSite || got.Secure != tc.secure || got.Partitioned != tc.partitioned {
					t.Errorf("%s: SameSite=%v Secure=%v Partitioned=%v, want %v/%v/%v",
						set.name, got.SameSite, got.Secure, got.Partitioned, tc.sameSite, tc.secure, tc.partitioned)
				}
			}
		})
	}
}
