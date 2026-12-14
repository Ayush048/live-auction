# Phase 3 — Authentication

**Goal:** bids are attributed to real accounts. The `X-Debug-User-ID` hack from Phase 1 is
removed.

**Prerequisite:** Phase 2 complete.

Read `AGENTS.md` first.

---

## Tasks

### 1. Password handling — `internal/user`

- `golang.org/x/crypto/bcrypt`, cost 12.
- `Register(ctx, email, password, displayName)` — validate email format, require password
  length >= 8, hash, insert. Return `ErrEmailTaken` on the unique violation (detect the
  Postgres error code `23505`; do not string-match the message).
- `Authenticate(ctx, email, password)` — fetch, `CompareHashAndPassword`, return
  `ErrInvalidCredentials`.
- **Return the same `ErrInvalidCredentials` for an unknown email and a wrong password**, and
  run the bcrypt comparison against a dummy hash when the user is not found, so response
  timing does not reveal which emails are registered.

### 2. Tokens — `internal/user/token.go`

- `github.com/golang-jwt/jwt/v5`, HS256, secret from `JWT_SECRET` (fail at startup if unset
  or shorter than 32 bytes).
- **Access token**: 15 minutes. Claims `sub` (user id), `name`, `exp`, `iat`.
- **Refresh token**: 30 days, random 32 bytes, stored **hashed** (SHA-256) in a new
  `refresh_tokens` table with `user_id`, `token_hash`, `expires_at`, `revoked_at`.
- **Rotate on every refresh**: issue a new refresh token and revoke the old one. If a
  revoked token is presented, revoke the entire family for that user — that is the signal
  of a stolen token.

Migration `000005_refresh_tokens` with an index on `token_hash`.

### 3. Endpoints

```
POST /api/auth/register   → 201, sets refresh cookie, returns access token + user
POST /api/auth/login      → 200, same
POST /api/auth/refresh    → 200, rotates cookie, returns new access token
POST /api/auth/logout     → 204, revokes the token and clears the cookie
GET  /api/me              → 200, current user
```

Refresh cookie: `HttpOnly`, `Secure` (except in dev over http), `SameSite=None` in prod
because the frontend is on a different origin, `Path=/api/auth`, `Max-Age` matching the
token. Getting `SameSite` wrong produces the confusing symptom where login works but refresh
silently does not — see `docs/DEPLOYMENT.md`.

### 4. Middleware

- `RequireAuth` — parse `Authorization: Bearer`, validate, put the user id and display name
  into the request context via a **typed, unexported context key**. Never a bare string key.
- `OptionalAuth` — same, but proceeds anonymously on failure. Used by catalogue and detail
  routes so logged-in users can see "your bid" highlighting.
- `ctxuser.From(ctx) (User, bool)` accessor; handlers never touch the key directly.

### 5. Wire into bidding

- `POST /api/auctions/:id/bids` requires auth. **Delete the `X-Debug-User-ID` path and its
  `TODO(phase-3)` comment.**
- `POST /api/auctions` requires auth; `seller_id` comes from the token, never the body.
- Self-bid check now uses the real authenticated user.

### 6. Rate limiting

- Token bucket per user id: 5 bids per 10 seconds, burst 5. In-memory
  `map[uuid]*bucket` with a mutex and periodic eviction of idle entries.
- Exceeded → `429` with `code: "rate_limited"` and a `Retry-After` header.
- Also apply a stricter IP-based limit to `/api/auth/login`: 10 per minute, to blunt
  credential stuffing.

### 7. Frontend

- `app/(auth)/login/page.tsx` and `register/page.tsx` — `EdgeLitPanel` forms matching the
  design system.
- `lib/auth/auth-store.ts` (Zustand): access token **in memory only**. Do not put it in
  `localStorage` — that is XSS-exfiltratable. The refresh cookie is what survives a reload.
- `lib/api/client.ts`: on `401`, call `/api/auth/refresh` once, then retry the original
  request. **Deduplicate concurrent refreshes** — share one in-flight promise, or five
  parallel 401s will fire five refreshes and the rotation will revoke the family.
- On app load, attempt a silent refresh to restore the session.
- Protected routes redirect to login with a `?next=` param.
- `BidFeed` highlights your own bids with the accent colour and a "you" label.
- Header shows display name and logout.

---

## Acceptance criteria

1. Register → logged in, cookie set, access token returned.
2. Logout → cookie cleared, protected routes redirect.
3. Reload the page → session restored via silent refresh, no re-login.
4. An expired access token triggers exactly **one** refresh, and the original request
   succeeds afterwards. Verify in the Network tab with 3 requests firing at once.
5. A revoked refresh token is rejected, and reusing it revokes the family.
6. `password` and `password_hash` never appear in any response body or log line. Grep to
   confirm.
7. Unknown email and wrong password are indistinguishable in both response and rough timing.
8. The 6th bid within 10 seconds returns `429` with `Retry-After`.
9. Bids display the correct bidder name; your own bids are visibly marked.
10. `X-Debug-User-ID` no longer exists anywhere in the codebase (grep must return nothing).
11. `go build ./... && go vet ./... && go test -race ./...` clean.
12. `pnpm build && pnpm lint` clean.

---

## Do not

- Do not store the access token in `localStorage` or a non-HttpOnly cookie.
- Do not log tokens, password hashes, or full cookie headers.
- Do not use a bare string as a context key.
- Do not add OAuth, email verification, or password reset. Out of scope.
- Do not add WebSocket auth yet — Phase 4, and it needs the ticket endpoint.
- Do not use `jwt.Parse` without explicitly checking the signing method is HMAC; accepting
  `alg: none` is a classic and total auth bypass.
