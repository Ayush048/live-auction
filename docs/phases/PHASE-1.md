# Phase 1 — Domain and REST (no real-time)

**Goal:** auctions and bids work end to end over plain HTTP, with a correct, lock-protected
bid transaction. The UI polls. Real-time replaces polling in Phase 2.

**Prerequisite:** Phase 0 complete.

Read `AGENTS.md` first. Rules 1, 2, 3, 6 and 7 all apply directly to this phase.

---

## Tasks

### 1. Migrations

`backend/migrations/`, `golang-migrate` format, each with a `.down.sql`.

`000001_users`:
```
id uuid pk default gen_random_uuid()
email citext unique not null
password_hash text not null          -- unused until Phase 3
display_name text not null
created_at timestamptz not null default now()
```

`000002_auctions`:
```
id uuid pk
seller_id uuid not null references users(id)
title text not null
description text not null default ''
image_url text
start_price_cents   bigint not null check (start_price_cents > 0)
min_increment_cents bigint not null check (min_increment_cents > 0)
reserve_price_cents bigint
current_price_cents bigint not null
current_winner_id uuid references users(id)
bid_count int not null default 0
starts_at timestamptz not null
ends_at   timestamptz not null
status text not null default 'scheduled'
seq     bigint not null default 0     -- per-auction event counter
version bigint not null default 0
created_at timestamptz not null default now()
updated_at timestamptz not null default now()

check (ends_at > starts_at)
index on (status, ends_at)            -- the closer's query in Phase 5
index on (status, created_at desc)    -- catalogue listing
```

`000003_bids`:
```
id uuid pk
auction_id uuid not null references auctions(id) on delete cascade
bidder_id  uuid not null references users(id)
amount_cents bigint not null check (amount_cents > 0)
idempotency_key text not null
seq bigint not null
created_at timestamptz not null default now()

unique (auction_id, idempotency_key)  -- makes retries safe
index on (auction_id, created_at desc)
```

`000004_auction_events`:
```
id uuid pk
auction_id uuid not null references auctions(id) on delete cascade
seq bigint not null
type text not null
payload jsonb not null
created_at timestamptz not null default now()

unique (auction_id, seq)
index on (auction_id, seq)            -- replay-from-seq
```

Enable `pgcrypto` and `citext` in `000000_extensions`.

### 2. sqlc

- `backend/sqlc.yaml` → engine postgres, queries in `internal/db/queries/`, output to
  `internal/db/gen/`, `emit_pointers_for_null_types: true`.
- Queries: `CreateUser`, `GetUserByID`, `CreateAuction`, `ListAuctions` (cursor-paginated by
  `(created_at, id)`), `GetAuctionByID`, `GetAuctionForUpdate` (**with `FOR UPDATE`**),
  `UpdateAuctionAfterBid`, `InsertBid`, `GetBidByIdempotencyKey`, `ListBidsForAuction`,
  `InsertAuctionEvent`, `NextAuctionSeq`.
- A `make generate` target. Commit the generated code.
- Override `uuid` to `github.com/google/uuid` and `timestamptz` to `time.Time`, otherwise
  every caller has to unwrap `pgtype` values. This adds one dependency beyond the list in
  `AGENTS.md`, which is deliberate.

### 3. Domain: `internal/auction`

- `Auction` struct, `Status` type, and the legal transition table.
- `MinNextBid(a Auction) int64` → `current_price_cents + min_increment_cents`, except when
  `bid_count == 0`, where it is `start_price_cents`.
- Sentinel errors: `ErrNotFound`, `ErrNotLive`, `ErrEnded`.
- **No SQL and no HTTP types in this package.**

### 4. Domain: `internal/bid` — the core of the phase

`Service.PlaceBid(ctx, params) (Result, error)` implementing `docs/ARCHITECTURE.md §4`
exactly, in one transaction:

1. `BEGIN`
2. `GetAuctionForUpdate` — **`SELECT ... FOR UPDATE`**. This is rule 3; it is not optional
   and must not be replaced with a version check. **Take the lock first**, before the
   idempotency check: otherwise two concurrent retries of the same key both miss the
   lookup and one hits a unique-violation instead of cleanly replaying.
3. `GetBidByIdempotencyKey` — if found, `COMMIT` and return the original result with
   `Replayed: true`. Do not place a second bid.
4. Validate, all inside the lock, returning the matching sentinel error:
   - `status == 'live'` → else `ErrAuctionNotLive`
   - `now() < ends_at` → else `ErrAuctionEnded`
   - `bidder_id != seller_id` → else `ErrSelfBid`
   - `amount >= MinNextBid(auction)` → else `ErrBidTooLow`
5. `seq = auction.seq + 1`
6. `InsertBid`
7. `UpdateAuctionAfterBid` — set price, winner, `bid_count+1`, `version+1`, `seq`, and the
   anti-snipe extension: if `ends_at - now() < 30s`, set `ends_at = now() + 30s`.
8. `InsertAuctionEvent` type `bid_placed` with the payload shape of
   `realtime.BidPlacedPayload`.
9. `COMMIT`
10. Return `Result{Bid, Auction, Seq, Extended bool}`.

Rules that apply here and will be checked in review:

- **Nothing is published or broadcast inside this transaction** (rule 2). Phase 2 adds
  publishing, and it goes strictly after the commit, in the caller.
- No HTTP calls, no sleeps, no external logging between `BEGIN` and `COMMIT` (rule 7).
- All amounts `int64` cents (rule 1).
- `defer tx.Rollback(ctx)` immediately after `BEGIN` — it is a no-op after a successful
  commit and guarantees cleanup on every error path.

### 5. HTTP: `internal/httpapi`

Routes:
```
GET  /api/auctions          ?status=&cursor=&limit=   cursor pagination
POST /api/auctions
GET  /api/auctions/:id      full snapshot incl. current seq and serverTime
GET  /api/auctions/:id/bids ?limit=50
POST /api/auctions/:id/bids Idempotency-Key header required
```

- Request/response DTOs live here, separate from domain structs. Field names `camelCase`.
- `GET /api/auctions/:id` returns a `realtime.SnapshotPayload`-shaped body plus `seq` and
  `serverTime`, so Phase 2 can reuse it unchanged.
- Map sentinel errors to status codes **in this package only**:
  `ErrBidTooLow` → 409, `ErrAuctionEnded`/`ErrAuctionNotLive` → 409, `ErrSelfBid` → 403,
  `ErrNotFound` → 404, anything else → 500 with the request ID logged.
- Error body: `{"code": "...", "message": "...", "requestId": "..."}` using
  `realtime.ErrorCode` values.
- Auth is not implemented yet. Read the bidder from an `X-Debug-User-ID` header, defaulting
  to a seeded user. **Mark it with `// TODO(phase-3): replace with real auth`.**

### 6. Seed data

`make seed` inserting 3 users and ~12 auctions: a mix of live (varied end times, some within
2 minutes), scheduled, and ended. Idempotent — safe to run twice.

### 7. Frontend

- `components/auction/AuctionCard.tsx` — image, title, price in **mono with `tabular-nums`**,
  countdown, bid count, status badge. Wrapped in `EdgeLitPanel`.
- `components/auction/PriceDisplay.tsx` — static for now, but with the final API
  (`valueCents`, `size`), so Phase 2 only changes its internals.
- `components/auction/CountdownTimer.tsx` — takes `endsAt` and `serverTimeOffsetMs`, and
  renders `Date.now() + offset` against `endsAt`. **Never the raw local clock.**
- `app/auctions/page.tsx` — server component, catalogue grid.
- `app/auctions/[id]/page.tsx` — server component fetching the snapshot, rendering detail
  with the two-column layout from `docs/FRONTEND.md` Part 3.
- TanStack Query provider, with the server-fetched snapshot used as `initialData`.
- **Polling**: `refetchInterval: 3000` on live auctions only. Phase 2 deletes this.
- Bid form posting to the REST endpoint with a `crypto.randomUUID()` idempotency key.

---

## Acceptance criteria

1. `make migrate-up` applies cleanly; `make migrate-down` reverses cleanly.
2. `make seed` populates data and is safe to run twice.
3. Catalogue lists auctions; pagination works past the first page.
4. Detail page shows price and a counting-down timer.
5. Placing a bid updates the price within 3 seconds (polling).
6. A bid below `MinNextBid` returns 409 with `code: "bid_too_low"` and the UI shows the message.
7. Bidding on your own auction returns 403 `self_bid`.
8. Bidding on an ended auction returns 409 `auction_closed`.
9. **Replaying the same `Idempotency-Key` returns the original bid and does not create a
   second row.** Verify with `SELECT count(*) FROM bids`.
10. **Concurrency test passes**: `TestPlaceBid_Concurrent` launches 50 goroutines bidding on
    one auction; assert exactly one final winner, `current_price_cents` equals the highest
    successful bid, and `bid_count` equals the number of `bids` rows. Must pass under
    `go test -race` and be run at least 10 times (`-count=10`).
11. `go build ./... && go vet ./... && go test -race ./...` clean.
12. `pnpm build && pnpm lint` clean.

---

## Do not

- Do not add WebSocket or SSE. Polling is correct for this phase and is deliberately
  temporary.
- Do not add real authentication.
- Do not use `float` for money anywhere, including in tests and seed data.
- Do not broadcast or publish anything from inside the bid transaction.
- Do not add an ORM.
- Do not implement the auction closer — Phase 5. Expired auctions may legitimately sit in
  `live` for now.

---

## Notes

Criterion 10 is the single most important check in the project. If it fails intermittently,
the lock is wrong — do not paper over it with a retry loop or an application mutex. A useful
sanity check: temporarily remove `FOR UPDATE` and confirm the test fails. If it still passes
without the lock, the test is not actually exercising concurrency.
