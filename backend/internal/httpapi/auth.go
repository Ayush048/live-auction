package httpapi

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"liveauction/internal/user"
)

const refreshCookieName = "refresh_token"

// refreshCookiePath scopes the cookie to the auth routes, so it is not attached to
// every API call.
const refreshCookiePath = "/api/auth"

type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type accountResponse struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
}

type sessionResponse struct {
	User accountResponse `json:"user"`
	// AccessToken is held in memory by the client. It is deliberately not a cookie:
	// localStorage and non-HttpOnly cookies are both readable by injected script.
	AccessToken string    `json:"accessToken"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// setRefreshCookie stores the refresh token as an HttpOnly cookie.
//
// In production the frontend and API are on different sites, so the cookie needs
// SameSite=None with Secure. In development both are on localhost, which counts as the
// same site, so Lax works and does not require HTTPS.
func (h *handlers) setRefreshCookie(w http.ResponseWriter, value string, expires time.Time) {
	cookie := &http.Cookie{
		Name:     refreshCookieName,
		Value:    value,
		Path:     refreshCookiePath,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   h.production,
		SameSite: http.SameSiteLaxMode,
	}
	crossSite(cookie, h.production)
	http.SetCookie(w, cookie)
}

// crossSite marks a cookie usable from the frontend's site in production.
//
// SameSite=None alone is not enough: a cross-site cookie is a third-party cookie, and
// browsers that block those drop it, so a reload finds no refresh token and signs the
// user out. Partitioned (CHIPS) keeps it under that block by storing one copy per
// top-level site, which is all this cookie ever needed.
func crossSite(cookie *http.Cookie, production bool) {
	if !production {
		return
	}
	cookie.SameSite = http.SameSiteNoneMode
	cookie.Partitioned = true
}

func (h *handlers) clearRefreshCookie(w http.ResponseWriter) {
	cookie := &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     refreshCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.production,
		SameSite: http.SameSiteLaxMode,
	}
	crossSite(cookie, h.production)
	http.SetCookie(w, cookie)
}

func (h *handlers) writeSession(w http.ResponseWriter, r *http.Request, acct accountResponse, issued user.Issued, status int) {
	h.setRefreshCookie(w, issued.Refresh, issued.RefreshExpiry)
	writeJSON(w, h.log, status, sessionResponse{
		User:        acct,
		AccessToken: issued.Access,
		ExpiresAt:   issued.AccessExpiry,
	})
}

func (h *handlers) register(w http.ResponseWriter, r *http.Request) {
	// Unlimited sign-ups are a way around every per-user limit in the system,
	// including the cap on concurrent sockets.
	if allowed, retryAfter := h.registerLimit.allow(clientIP(r)); !allowed {
		tooManyRequests(w, r, h.log, retryAfter)
		return
	}

	var req registerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		badRequest(w, r, h.log, "malformed request body")
		return
	}

	created, err := h.users.Register(r.Context(), req.Email, req.Password, req.DisplayName)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}

	issued, err := h.tokens.Issue(r.Context(), created)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}

	h.writeSession(w, r, accountResponse{
		ID:          created.ID.String(),
		Email:       created.Email,
		DisplayName: created.DisplayName,
	}, issued, http.StatusCreated)
}

func (h *handlers) login(w http.ResponseWriter, r *http.Request) {
	// Keyed by IP rather than by email, so an attacker cannot lock a victim out by
	// hammering their address.
	if ok, retryAfter := h.loginLimit.allow(clientIP(r)); !ok {
		tooManyRequests(w, r, h.log, retryAfter)
		return
	}

	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		badRequest(w, r, h.log, "malformed request body")
		return
	}

	found, err := h.users.Authenticate(r.Context(), req.Email, req.Password)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}

	issued, err := h.tokens.Issue(r.Context(), found)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}

	h.writeSession(w, r, accountResponse{
		ID:          found.ID.String(),
		Email:       found.Email,
		DisplayName: found.DisplayName,
	}, issued, http.StatusOK)
}

func (h *handlers) refresh(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(refreshCookieName)
	if err != nil || cookie.Value == "" {
		unauthorized(w, r, h.log)
		return
	}

	account, issued, err := h.tokens.Rotate(r.Context(), cookie.Value)
	if err != nil {
		// Either way the client's credential is now worthless, so clear it rather than
		// leaving a cookie that will keep failing.
		h.clearRefreshCookie(w)
		if errors.Is(err, user.ErrTokenReuse) {
			h.log.WarnContext(r.Context(), "refresh token reuse detected, family revoked", "ip", clientIP(r))
		}
		writeError(w, r, h.log, err)
		return
	}

	h.writeSession(w, r, accountResponse{
		ID:          account.ID.String(),
		Email:       account.Email,
		DisplayName: account.DisplayName,
	}, issued, http.StatusOK)
}

func (h *handlers) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(refreshCookieName); err == nil && cookie.Value != "" {
		if err := h.tokens.Revoke(r.Context(), cookie.Value); err != nil {
			writeError(w, r, h.log, err)
			return
		}
	}
	h.clearRefreshCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) me(w http.ResponseWriter, r *http.Request) {
	caller, ok := userFrom(r.Context())
	if !ok {
		unauthorized(w, r, h.log)
		return
	}
	found, err := h.users.ByID(r.Context(), caller.ID)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	writeJSON(w, h.log, http.StatusOK, accountResponse{
		ID:          found.ID.String(),
		Email:       found.Email,
		DisplayName: found.DisplayName,
	})
}

// wsTicket mints a short-lived, single-use credential for the WebSocket upgrade.
//
// The browser WebSocket constructor cannot set an Authorization header, so the access
// token cannot travel on the upgrade request. A ticket in the query string can, and is
// worthless 30 seconds later.
func (h *handlers) wsTicket(w http.ResponseWriter, r *http.Request) {
	caller, ok := userFrom(r.Context())
	if !ok {
		unauthorized(w, r, h.log)
		return
	}
	ticket, expiresAt, err := h.ws.IssueTicket(caller.ID, caller.DisplayName)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	writeJSON(w, h.log, http.StatusOK, map[string]any{
		"ticket":    ticket,
		"expiresAt": expiresAt,
	})
}

func clientIP(r *http.Request) string {
	// chi's RealIP middleware has already normalised this.
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func retryAfterSeconds(d time.Duration) string {
	return strconv.Itoa(max(1, int(d.Seconds()+0.999)))
}
