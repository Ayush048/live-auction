# Live Auction — Build Plan

Seven phases. Each one ends with something that runs and that you can demo, so you are never
more than a few evenings away from a working app. Rough estimates assume evenings/weekends.

Resist reordering. The temptation is to build auth and a polished UI first; that delays the
interesting part by weeks and the interesting part is why you are doing this.

---

## Phase 0 — Foundations (half a day)

- `brew install go` (not currently installed on this machine), plus `sqlc`, `golang-migrate`, `air` for hot reload.
- Repo layout:

```
live-auction/
  backend/
    cmd/api/main.go
    internal/{auction,bid,user,realtime,httpapi,db,config}/
    migrations/
    sqlc.yaml
  frontend/            # pnpm create next-app, TS + Tailwind + App Router
  docker-compose.yml   # postgres:16, redis:7
  Makefile
  docs/
```

- `docker compose up`, confirm Postgres is reachable.
- Go server with `/healthz`, structured logging via `log/slog`, graceful shutdown on SIGTERM.
- Next.js app that calls `/healthz` and renders the result.

**Done when:** both halves run, the frontend displays a value fetched from Go, and
`Ctrl-C` shuts the server down cleanly instead of killing it.

**Learn:** Go project layout, `context` propagation from signal to handler, CORS for a
cross-origin SPA.

---

## Phase 1 — Domain + REST, no real-time yet (2–3 days)

- Migrations for `users`, `auctions`, `bids`, `auction_events`.
- `sqlc` wired up; typed queries generated.
- CRUD: create auction, list auctions (cursor pagination), get one auction.
- **The bid transaction from ARCHITECTURE §4** — `FOR UPDATE`, validation, event row.
- Hardcode a user ID for now. Auth comes later on purpose.
- Frontend: catalogue page and detail page, polling every 3 seconds.

**Done when:** you can place bids from the UI and see the price change — via polling.

**Learn:** `pgx`, transactions, row locking, cents-not-floats, cursor pagination.

> Keep the polling version around. In phase 2 you will replace it and feel the difference,
> and you'll have a reference point for *why* real-time is worth the complexity.

---

## Phase 2 — SSE (2–3 days) ← the first real milestone

- Broker: `map[auctionID]map[chan Event]struct{}`, guarded by a mutex, with register,
  unregister and publish.
- `GET /api/auctions/:id/stream`: correct headers, `http.Flusher` on every write,
  15-second heartbeat, and teardown on `r.Context().Done()`.
- Bid handler publishes `BidPlaced` **after commit**.
- Frontend: `useAuctionStream` hook using `EventSource`, patching the TanStack Query cache.
- Delete the polling.

**Done when:** two browser windows are open, a bid in one appears in the other instantly,
and killing the backend mid-stream causes a clean automatic reconnect.

**Learn:** the SSE wire format, flushing and buffering, connection lifecycle tied to request
context, `EventSource` reconnect semantics, goroutine cleanup (watch `/debug/pprof/goroutine`
and confirm the count returns to baseline after clients disconnect — this is where you find
your first leak).

---

## Phase 3 — Auth (2 days)

- Register/login, bcrypt, JWT access token (15 min) + refresh token in an httpOnly cookie.
- Middleware putting the user into the request context.
- Real `bidder_id` on bids; reject self-bidding.
- Per-user rate limit on the bid endpoint.
- Frontend: login/register, auth context, protected routes, 401 → refresh → retry.

**Done when:** bids are attributed to real accounts and an expired token silently refreshes.

**Learn:** JWT trade-offs (why short-lived, why refresh tokens are cookies), bcrypt cost,
middleware with `context.WithValue`.

---

## Phase 4 — WebSocket (3–4 days) ← the heart of it

- The Hub from ARCHITECTURE §5: owning goroutine, rooms map, register/unregister/broadcast.
- `Client` with `readPump` / `writePump`, buffered `send`, ping/pong deadlines,
  **and the slow-consumer drop.**
- `POST /ws/ticket` + `Origin` validation on upgrade.
- Bidding moves to the socket; subscribe/unsubscribe multiplexing.
- `outbid` events to the specific previous winner; presence/viewer counts.
- Reconnect-with-`lastSeq` replay from `auction_events`.
- Frontend: `useAuctionSocket` with exponential backoff + jitter, a visible connection-status
  indicator, and optimistic bids reconciled by idempotency key.

**Done when:** three tabs bidding against each other all stay consistent, and pulling your
network cable for 20 seconds results in a reconnect that catches up to exactly the right
state with no duplicate or missing events.

**Learn:** the hub pattern, backpressure, ping/pong keepalive, WS auth, CSWSH, and the
difference between at-most-once and at-least-once delivery.

**Deliberate experiment:** remove the slow-consumer drop, throttle one tab to 2G in devtools,
and watch every other client freeze. Then put it back. Nothing teaches backpressure faster.

---

## Phase 5 — Auction lifecycle (2–3 days)

- Closer goroutine with `FOR UPDATE SKIP LOCKED`.
- Lazy close on read.
- `time.AfterFunc` for imminent endings, rescheduled on anti-snipe extension.
- Anti-sniping extension + `extended` event; countdown visibly jumps.
- Winner determination, reserve price, `ended` event.
- Frontend: countdown using the server-time offset, "auction extended" toast, end state.

**Done when:** an auction ends on its own with the backend untouched, and a bid in the final
seconds visibly pushes the clock out.

**Learn:** `SKIP LOCKED` as a job-queue primitive, timer management, clock skew,
idempotent closing (a close that runs twice must not change the result).

---

## Phase 6 — Hardening (3–4 days)

- The concurrency test: 100 goroutines, one auction, exactly one winner.
- testcontainers-backed integration tests; `-race` everywhere.
- `k6` load test: 1k SSE subscribers + 50 bids/sec; profile heap and goroutines.
- Prometheus metrics: connection count, bids/sec, broadcast latency, dropped clients.
- Request IDs through logs; structured error responses.
- Dockerfile (multi-stage, distroless) and CI running build + lint + test.

**Done when:** the load test passes without goroutine growth over 10 minutes.

**Learn:** `pprof`, load testing, what to actually instrument, multi-stage Docker builds.

---

## Phase 7 — Deploy + optional extras (2 days)

Deployment per `DEPLOYMENT.md`. Then pick from these, in rough order of learning value:

- **Proxy/maximum bidding** — eBay-style auto-bidding. Hardest logic in the project.
- **Redis pub/sub** — swap the in-process event bus so you can run 2+ backend instances.
  Immediately exposes everything the single-instance design was quietly hiding.
- **Postgres `LISTEN/NOTIFY`** — the same fan-out without Redis. Good comparison exercise.
- **Outbox pattern** — guarantee no event is lost between commit and broadcast.
- **Image uploads** to S3/R2 with presigned URLs.
- **Seller analytics** with a live-updating chart over SSE.

---

## Time

| Phase | Estimate |
| --- | --- |
| 0 Foundations | 0.5 day |
| 1 Domain + REST | 2–3 days |
| 2 SSE | 2–3 days |
| 3 Auth | 2 days |
| 4 WebSocket | 3–4 days |
| 5 Lifecycle | 2–3 days |
| 6 Hardening | 3–4 days |
| 7 Deploy | 2 days |

**~17–24 days of focused work**, so six to eight weeks of evenings. Phases 0–2 alone
(under a week) already give you a working real-time app, which is a good first checkpoint
to decide whether you want to continue.

---

## How to use this with me

Work phase by phase. Start a fresh chat per phase, point at this doc, and say which phase
you are on. Best results come from asking me to explain the tricky part *before* writing it —
particularly the bid transaction (§4) and the hub (§5) — rather than generating it and
reading afterwards. Since this is for learning, consider writing the hub yourself from the
design and asking me to review it; that reverses the usual flow in a way that works much
better for retention.
