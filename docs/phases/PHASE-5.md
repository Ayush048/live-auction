# Phase 5 — Auction lifecycle

**Goal:** auctions start and end on their own, anti-sniping is visible, and winners are
determined correctly.

**Prerequisite:** Phase 4 complete.

Read `AGENTS.md` first. See `docs/ARCHITECTURE.md` §6.

---

## Tasks

### 1. Closer — `internal/auction/closer.go`

Three layered mechanisms. Each alone has a hole; together they are correct even on a free
host that sleeps (see `docs/DEPLOYMENT.md`).

**(a) Ticker worker.** Every 1 second:

```sql
SELECT * FROM auctions
 WHERE status = 'live' AND ends_at <= now()
 ORDER BY ends_at
   FOR UPDATE SKIP LOCKED
 LIMIT 100;
```

`SKIP LOCKED` is what makes this safe with multiple instances: two workers never claim the
same row and neither blocks. Close each claimed auction in its own transaction.

**(b) Lazy close on read.** Any handler loading an auction with `status='live'` and
`ends_at <= now()` closes it first, then returns the closed state. **This is what keeps the
app correct when the process has been asleep** — the auction closes the instant anyone
looks, so no user ever observes a wrong state.

**(c) Precise timer.** For auctions ending within the next 60 seconds, schedule a
`time.AfterFunc` so the close lands on the exact second rather than up to 1s late. Keep a
`map[auctionID]*time.Timer` guarded by a mutex. **Reschedule whenever anti-sniping moves
`ends_at`**, and `Stop()` the old timer. Clean up on close and on shutdown.

### 2. Close logic

`CloseAuction(ctx, auctionID)` — one transaction:

1. `SELECT ... FOR UPDATE`.
2. **If status is already terminal, return successfully with no changes.** Closing must be
   idempotent — all three mechanisms can race on the same auction, and a second close must
   not alter the result.
3. Determine the outcome:
   - no bids → `ended_unsold`
   - `reserve_price_cents` set and `current_price_cents < reserve` → `ended_unsold`,
     `reserveMet: false`
   - otherwise → `ended_sold`, winner is `current_winner_id`
4. `seq+1`, insert an `ended` event.
5. `COMMIT`, then publish (rule 2 — after the commit, never inside).

### 3. Starter

Same pattern for `scheduled → live` when `starts_at <= now()`. Publish an `auction_started`
event. Simpler: no winner logic, no reserve.

### 4. Anti-sniping event

The extension already happens in the Phase 1 bid transaction. Now surface it:

- When `result.Extended` is true, publish `extended` with the new `endsAt` and
  `extendedBySecs`.
- Reschedule the precise timer for that auction.

### 5. Lifecycle wiring

- Start the closer and starter from `cmd/api/main.go`, passing the root context.
- Both must stop cleanly on shutdown — the graceful shutdown path waits for them via a
  `sync.WaitGroup`, and all pending timers are stopped.

### 6. Frontend

- **Extension animation**: on `extended`, the timer scales to 1.08 and back (transform
  only), switches to `--color-warn` for 2s, and a toast reads "Auction extended — someone
  bid in the final seconds".
- **Final minute**: under 60s remaining the timer turns amber and pulses once per second.
  It must be the only animating element on the page at that point.
- **Ended state**: the panel desaturates, the bid form is replaced by the outcome —
  "Won by <name> at ₹X", "Reserve not met", or "No bids".
- **Winner reveal**: if the current user won, show a prominent accent-bordered result panel.
- Catalogue cards reflect status changes live, moving between live and ended treatments
  without a refetch.
- All of the above respects `prefers-reduced-motion`.

---

## Acceptance criteria

1. An auction whose `ends_at` passes closes **within 2 seconds** with no user interaction,
   and all connected clients receive `ended`.
2. A `scheduled` auction flips to `live` at `starts_at` and begins accepting bids.
3. A bid in the final 30 seconds extends `ends_at` by 30s; every client sees the countdown
   visibly jump and the extension toast.
4. An extended auction closes at the **new** time, not the original — the precise timer was
   rescheduled.
5. An auction with no bids closes as `ended_unsold`.
6. An auction below its reserve closes as `ended_unsold` with `reserveMet: false`, even
   though bids exist.
7. An auction above its reserve closes as `ended_sold` with the correct winner.
8. **A bid placed after close is rejected** with `auction_closed`, including one sent over
   the socket at the exact moment of closing.
9. **Idempotent close**: calling `CloseAuction` twice produces no second event and does not
   change the outcome. Assert `SELECT count(*) FROM auction_events WHERE type='ended'` is 1.
10. **Sleep simulation**: stop the API for 2 minutes while an auction's end time passes,
    restart it, and load the auction. It is closed with the correct winner, and the close
    event exists exactly once.
11. **Multi-instance safety**: run two API processes against one database; an auction closes
    exactly once, with one `ended` event. This is what `SKIP LOCKED` buys.
12. Shutdown during an active close completes cleanly without a panic or a leaked timer.
13. `go test -race ./...` clean, including a test that races the closer against a bid.
14. `pnpm build && pnpm lint` clean.

---

## Do not

- Do not poll every 100ms "to be precise" — that is what the `AfterFunc` timer is for.
- Do not close auctions without `FOR UPDATE SKIP LOCKED`.
- Do not publish the `ended` event inside the transaction.
- Do not skip the lazy-close path; the deployment plan depends on it.
- Do not let a closed auction be reopened or re-closed. Transitions move forward only.
- Do not use the client clock to decide an auction has ended — the UI reaching 00:00 is a
  display concern. Only the server closes auctions.

---

## Notes

The race in criterion 13 is the interesting one: a bid arriving at the same instant the
closer fires. The row lock serialises them, so exactly one of two things happens — the bid
commits first and extends the auction (so the close finds it no longer due), or the close
commits first and the bid is rejected. Both are correct. What must never happen is a bid
landing on an already-ended auction.
