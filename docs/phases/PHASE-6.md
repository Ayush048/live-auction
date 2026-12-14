# Phase 6 — Hardening

**Goal:** prove the system is correct under concurrency and stable under load, and make it
observable. No new features.

**Prerequisite:** Phase 5 complete.

Read `AGENTS.md` first.

---

## Tasks

### 1. Integration tests with a real database

- `testcontainers-go` spinning up `postgres:16` per package, migrations applied in
  `TestMain`.
- Each test runs in a transaction that is rolled back, or against a uniquely-named schema.
  Tests must not depend on execution order or on each other's data.
- A `t.Helper()` fixture builder: `newAuction(t, withEndsIn(30*time.Second), withBids(3))`.

### 2. The concurrency suite

This is the heart of the phase. All must run under `-race` and `-count=10`.

- `TestPlaceBid_Concurrent` — 100 goroutines, one auction. Assert: exactly one
  `current_winner_id`; `current_price_cents` equals the maximum successful bid;
  `bid_count` equals `SELECT count(*) FROM bids`; `seq` values are unique and contiguous.
- `TestPlaceBid_Idempotent_Concurrent` — 20 goroutines sending the **same**
  idempotency key. Exactly one row is created and all 20 receive the same bid id.
- `TestCloser_Concurrent` — 5 closer instances against one due auction. Exactly one
  `ended` event.
- `TestCloser_RacesBid` — a bid and a close fired at the same instant, repeated 100 times.
  Either outcome is acceptable; a bid landing on an ended auction is not.
- `TestHub_ConcurrentRegistration` — 100 clients registering and unregistering while events
  broadcast. No panic, no deadlock, and `rooms` is empty at the end.
- `TestHub_SlowConsumerDropped` — a client that never drains `send` is dropped, and other
  clients in the same room still receive every event.

### 3. Transport tests

- Real WebSocket client: connect, subscribe, bid, assert the broadcast arrives.
- Kill the connection mid-stream, reconnect with `lastSeq`, assert the replay contains
  exactly the missed events, in order, with no duplicates.
- Reconnect with a `lastSeq` more than 100 behind → assert a `snapshot` arrives instead.
- SSE: assert the wire format byte-for-byte, including `id:`, `event:`, the blank-line
  terminator, and the heartbeat.

### 4. Load testing

`loadtest/` with `k6` scripts. **Run against a local instance only — never against free-tier
production** (`docs/DEPLOYMENT.md`).

- `sse-soak.js` — 1,000 concurrent SSE subscribers held for 10 minutes.
- `ws-bid-storm.js` — 200 WebSocket clients, 50 bids/sec against 10 auctions.
- `mixed.js` — both at once, plus catalogue browsing.

Record a baseline in `loadtest/RESULTS.md`: p50/p95/p99 broadcast latency, memory, goroutine
count, dropped clients.

### 5. Profiling

- `/debug/pprof` behind an env flag, **disabled by default and never enabled in production**.
- During `sse-soak`, capture heap and goroutine profiles at t=0, t=5min, t=10min.
- **Goroutine count must be flat** after the ramp. Growth means a leaked subscription — find
  it rather than restarting to mask it.
- Record `go tool pprof` findings in `loadtest/RESULTS.md`.

### 6. Metrics

`prometheus/client_golang` at `/metrics`:

- `auction_ws_connections` (gauge), `auction_sse_connections` (gauge)
- `auction_bids_total{result}` (counter: accepted, too_low, closed, rate_limited)
- `auction_broadcast_latency_seconds` (histogram — commit to client write)
- `auction_dropped_clients_total` (counter)
- `auction_bid_tx_duration_seconds` (histogram — watch for lock contention)
- `auction_closed_total{outcome}`
- Standard Go runtime collectors.

### 7. Observability

- Request ID from the chi middleware flows into every log line via a `slog` handler that
  pulls it from the context.
- The request ID is returned in error bodies and in the `X-Request-ID` header.
- Log at `info` on state transitions (bid accepted, auction closed, client dropped), `warn`
  on rejections, `error` only on genuine faults. **A rejected bid is not an error.**
- No PII in logs: no emails, no tokens, no password hashes.

### 8. Build and CI

- `backend/Dockerfile` — multi-stage, `CGO_ENABLED=0`, final stage
  `gcr.io/distroless/static-debian12`, non-root user, `/healthz`-based `HEALTHCHECK`.
- `.github/workflows/ci.yml`: Go build, `vet`, `golangci-lint`, `go test -race ./...`;
  frontend `pnpm build`, `pnpm lint`, `tsc --noEmit`. Cache both toolchains.
- CI fails on any race detector report.

### 9. Frontend performance

Implement `docs/FRONTEND.md` §2.5:

- `lib/realtime/event-buffer.ts` — coalesce incoming events in a single
  `requestAnimationFrame`, applying one React update per frame rather than one per event.
- Cap visible updates at ~10/sec per element; show the latest value and skip intermediate
  animations beyond that.
- Virtualize `BidFeed` past 50 rows with TanStack Virtual.
- `content-visibility: auto` on off-screen catalogue cards.
- Audit every animation: `transform` and `opacity` only (rule 13). Fix any that animate
  `box-shadow`, `filter`, or layout properties.
- Gate the conic sweep and grain off on low-end devices.

### 10. Accessibility audit

- Contrast: every text/background pair clears 4.5:1. The muted greys will be the failures.
- `aria-live="polite"` on prices, `assertive` on outbid.
- Full keyboard path: browse, open an auction, place a bid, log out.
- Visible 2px accent focus rings everywhere.
- Status is never conveyed by colour alone.
- Axe DevTools reports zero critical issues.

---

## Acceptance criteria

1. The full concurrency suite passes under `-race -count=10`, with no flakes.
2. `sse-soak` holds 1,000 subscribers for 10 minutes; **goroutine count flat**, memory
   stable after warm-up.
3. `ws-bid-storm`: p95 broadcast latency under 100ms locally; zero dropped bids.
4. No goroutine or memory leak across the 10-minute soak, evidenced by the captured
   profiles.
5. `/metrics` exposes every metric listed, with sane values under load.
6. Every log line in a request path carries a request ID.
7. `docker build` produces an image under 30MB that runs as non-root.
8. CI passes on a clean checkout.
9. Catalogue holds 60fps with 12 live auctions updating — verified in the Performance panel,
   not assumed.
10. Axe reports zero critical issues; manual keyboard pass succeeds.
11. `loadtest/RESULTS.md` records the baseline numbers.

---

## Do not

- Do not add features. If something is missing, note it for Phase 7.
- Do not "fix" a flaky concurrency test with a retry, a sleep, or an application-level
  mutex. A flake here means the locking is wrong.
- Do not leave `/debug/pprof` enabled by default.
- Do not run load tests against a deployed free-tier instance.
- Do not log emails, tokens, or hashes.
- Do not disable the race detector in CI.

---

## Notes

If the goroutine count climbs during the soak, the cause is almost always a subscription
whose cleanup is not deferred, or an SSE handler that returns without calling its
unsubscribe func. Take a goroutine profile at t=10min and look for many goroutines parked on
the same channel receive — that stack trace names the leak directly.
