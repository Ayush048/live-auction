package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"liveauction/internal/auction"
	"liveauction/internal/bid"
	"liveauction/internal/realtime"
	"liveauction/internal/user"
	"time"
)

// writeJSON encodes v as the response body. A failure here means the client vanished
// mid-write, so there is nothing useful left to send; it is logged and dropped.
func writeJSON(w http.ResponseWriter, log *slog.Logger, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Warn("write response body", "error", err)
	}
}

// writeError maps a domain error to its HTTP representation.
//
// This mapping lives here and nowhere else: domain packages return sentinel errors and
// must not know about status codes.
func writeError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	status, code := http.StatusInternalServerError, realtime.ErrCodeInternal
	message := "Something went wrong."

	switch {
	case errors.Is(err, user.ErrInvalidCredentials), errors.Is(err, user.ErrInvalidToken),
		errors.Is(err, user.ErrTokenReuse):
		// Deliberately one message for all three: distinguishing "unknown email" from
		// "wrong password" tells an attacker which addresses are registered.
		status, code, message = http.StatusUnauthorized, realtime.ErrCodeUnauthorized, "Invalid email or password."
	case errors.Is(err, user.ErrEmailTaken):
		status, code, message = http.StatusConflict, realtime.ErrCodeInvalidMessage, "That email is already registered."
	case errors.Is(err, user.ErrInvalidEmail):
		status, code, message = http.StatusBadRequest, realtime.ErrCodeInvalidMessage, "Enter a valid email address."
	case errors.Is(err, user.ErrWeakPassword):
		status, code, message = http.StatusBadRequest, realtime.ErrCodeInvalidMessage, "Password must be at least 8 characters."
	case errors.Is(err, user.ErrDisplayNameInvalid):
		status, code, message = http.StatusBadRequest, realtime.ErrCodeInvalidMessage, "Display name is required."
	case errors.Is(err, auction.ErrNotFound):
		status, code, message = http.StatusNotFound, realtime.ErrCodeNotFound, "Auction not found."
	case errors.Is(err, auction.ErrNotLive):
		status, code, message = http.StatusConflict, realtime.ErrCodeAuctionClosed, "This auction is not accepting bids."
	case errors.Is(err, auction.ErrEnded):
		status, code, message = http.StatusConflict, realtime.ErrCodeAuctionClosed, "This auction has ended."
	case errors.Is(err, bid.ErrTooLow):
		status, code, message = http.StatusConflict, realtime.ErrCodeBidTooLow, "Your bid is below the minimum next bid."
	case errors.Is(err, bid.ErrSelfBid):
		status, code, message = http.StatusForbidden, realtime.ErrCodeSelfBid, "You cannot bid on your own auction."
	case errors.Is(err, bid.ErrMissingIdempotency):
		status, code, message = http.StatusBadRequest, realtime.ErrCodeInvalidMessage, "Idempotency-Key header is required."
	}

	requestID := middleware.GetReqID(r.Context())
	if status >= http.StatusInternalServerError {
		log.ErrorContext(r.Context(), "request failed", "request_id", requestID, "error", err)
	} else {
		log.WarnContext(r.Context(), "request rejected", "request_id", requestID, "code", code, "error", err)
	}

	writeJSON(w, log, status, realtime.ErrorPayload{Code: code, Message: message, RequestID: requestID})
}

// unauthorized reports a missing or invalid credential.
func unauthorized(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
	requestID := middleware.GetReqID(r.Context())
	writeJSON(w, log, http.StatusUnauthorized, realtime.ErrorPayload{
		Code:      realtime.ErrCodeUnauthorized,
		Message:   "Sign in to continue.",
		RequestID: requestID,
	})
}

// tooManyRequests reports a rate limit, with the wait before retrying.
func tooManyRequests(w http.ResponseWriter, r *http.Request, log *slog.Logger, retryAfter time.Duration) {
	w.Header().Set("Retry-After", retryAfterSeconds(retryAfter))
	requestID := middleware.GetReqID(r.Context())
	log.WarnContext(r.Context(), "rate limited", "request_id", requestID, "path", r.URL.Path)
	writeJSON(w, log, http.StatusTooManyRequests, realtime.ErrorPayload{
		Code:      realtime.ErrCodeRateLimited,
		Message:   "Too many attempts. Please wait a moment.",
		RequestID: requestID,
	})
}

// badRequest reports a malformed request that never reached the domain layer.
func badRequest(w http.ResponseWriter, r *http.Request, log *slog.Logger, message string) {
	requestID := middleware.GetReqID(r.Context())
	log.WarnContext(r.Context(), "bad request", "request_id", requestID, "reason", message)
	writeJSON(w, log, http.StatusBadRequest, realtime.ErrorPayload{
		Code:      realtime.ErrCodeInvalidMessage,
		Message:   message,
		RequestID: requestID,
	})
}
