package httpapi

import (
	"context"
	"log/slog"

	"github.com/go-chi/chi/v5/middleware"
)

// requestLogHandler attaches the request ID to every log record made with a request
// context, so a line written deep in the bid service can still be traced back to the
// request that caused it without passing the id down by hand.
type requestLogHandler struct {
	slog.Handler
}

// NewRequestLogger wraps a handler so that request-scoped logs carry their request ID.
func NewRequestLogger(inner slog.Handler) *slog.Logger {
	return slog.New(&requestLogHandler{Handler: inner})
}

func (h *requestLogHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := middleware.GetReqID(ctx); id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, record)
}

func (h *requestLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &requestLogHandler{Handler: h.Handler.WithAttrs(attrs)}
}

func (h *requestLogHandler) WithGroup(name string) slog.Handler {
	return &requestLogHandler{Handler: h.Handler.WithGroup(name)}
}
