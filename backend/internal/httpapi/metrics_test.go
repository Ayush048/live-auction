package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMetricsEndpointAccess(t *testing.T) {
	t.Parallel()

	const token = "metrics-token-long-enough"

	tests := []struct {
		name       string
		production bool
		configured string
		header     string
		want       int
	}{
		{name: "token configured and presented", configured: token, header: "Bearer " + token, want: http.StatusOK},
		{name: "token configured but absent", configured: token, want: http.StatusNotFound},
		{name: "token configured but wrong", configured: token, header: "Bearer wrong-token-entirely", want: http.StatusNotFound},
		// Without a token production serves no metrics at all, so a misconfigured
		// deployment fails closed rather than publishing its internals.
		{name: "production without a token", production: true, want: http.StatusNotFound},
		// Development keeps it open so a local scraper needs no setup.
		{name: "development without a token", want: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			router := Router(Deps{
				Log:          slog.New(slog.NewJSONHandler(io.Discard, nil)),
				Production:   tc.production,
				MetricsToken: tc.configured,
			})

			req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Errorf("GET /metrics = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
