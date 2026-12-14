# Live Auction — Architecture

A real-time auction platform. Sellers list items with a start price and an end time;
buyers place bids and every connected viewer sees the price move within milliseconds.

The point of the project is backend depth: concurrency, transactional correctness under
contention, and two different real-time transports (WebSocket and SSE) used side by side
so the trade-offs between them become concrete.

---

## 1. Stack

**Frontend**

| Concern | Choice | Why |
| --- | --- | --- |
| Framework | Next.js (App Router) + TypeScript | Server components for the catalogue, client components for the live parts |
| Server state | TanStack Query | Cache + refetch; real-time events patch the cache directly |
| Client state | Zustand (small store) | Connection status, local optimistic bids |
| Styling | Tailwind + shadcn/ui | Fast, and you already have experience with it |
| Transports | Native `WebSocket`, native `EventSource` | No wrapper library — the point is to learn the primitives |

**Backend**

| Concern | Choice | Why |
| --- | --- | --- |
| Language | Go 1.23+ | Goroutines and channels map almost one-to-one onto a connection hub |
| Router | `chi` | Stdlib-shaped, no magic, easy middleware |
| WebSocket | `github.com/coder/websocket` | Modern, context-aware (this is the library formerly called `nhooyr/websocket`) |
| DB driver | `pgx/v5` | Best-in-class Postgres driver, native `LISTEN/NOTIFY` support |
| Queries | `sqlc` | Writes real SQL, generates typed Go — you learn SQL instead of an ORM |
| Migrations | `golang-migrate` | Plain `.sql` files, versioned |
| Database | Postgres 16 | Row locking is the heart of the bidding logic |
| Cache / pub-sub | Redis (optional, phase 5) | Only needed when you run more than one backend instance |
| Auth | JWT access token + refresh cookie | Forces you to solve WebSocket auth properly |

**Local dev:** `docker compose` for Postgres and Redis, Go and Next.js running natively.

> Toolchain check on this machine: Node 26 and pnpm 12 are present, Docker 27 is present,
> **Go is not installed** (`brew install go`), and there is no local `psql` client
> (Postgres will run in Docker; `brew install libpq` if you want a CLI).

---

## 2. System shape

```
                    ┌──────────────────────────────┐
                    │  Next.js (Vercel)            │
                    │  - SSR catalogue, auth pages │
                    │  - Client components hold    │
                    │    the live connections      │
                    └───────┬───────────┬──────────┘
                            │           │
             HTTPS / REST   │           │  WSS + SSE  (direct to Go,
             (JSON)         │           │   NOT proxied through Next)
                            ▼           ▼
                    ┌──────────────────────────────┐
                    │  Go API server               │
                    │                              │
                    │  HTTP handlers ──┐           │
                    │                  ▼           │
                    │            Bid Service       │
                    │         (tx + row lock)      │
                    │                  │           │
                    │                  ▼           │
                    │            Event Bus         │
                    │             ╱        ╲       │
                    │      WS Hub            SSE   │
                    │     (rooms)          Broker  │
                    │                              │
                    │  Auction Closer (goroutine)  │
                    └───────────┬──────────────────┘
                                │
                                ▼
                        ┌───────────────┐
                        │  Postgres     │
                        └───────────────┘
```

**The key rule:** real-time connections go browser → Go directly. Never tunnel a WebSocket
through a Next.js route handler. Serverless platforms kill long-lived requests, and even
on a long-running Node server you would just be adding a hop and a second failure point.

---

## 3. Data model

```
users           id, email, password_hash, display_name, created_at

auctions        id, seller_id, title, description, image_url,
                start_price_cents, min_increment_cents, reserve_price_cents (nullable),
                current_price_cents, current_winner_id (nullable), bid_count,
                starts_at, ends_at, status, version, created_at, updated_at

bids            id, auction_id, bidder_id, amount_cents, created_at,
                idempotency_key, seq

auction_events  id, auction_id, seq, type, payload (jsonb), created_at

watchlist       user_id, auction_id, created_at
```

**Money is `bigint` cents.** Never floats. This is the single most common bug in
auction/payment code.

**`status`** is an enum: `draft → scheduled → live → ended_sold | ended_unsold | cancelled`.
Transitions only ever move forward, which makes the state machine easy to assert in tests.

**`seq`** is a per-auction monotonic counter, incremented inside the same transaction as the
bid. It is what makes reconnection correct — see §5.

**`auction_events`** is an append-only log of everything that happened. It serves three
purposes: it lets a reconnecting client replay what it missed, it gives you an audit trail
when someone disputes a result, and it is the backing store for SSE's `Last-Event-ID`.

---

## 4. The bidding transaction

This is the core of the project and where most of the learning lives.

```
BEGIN;

SELECT * FROM auctions WHERE id = $1 FOR UPDATE;   -- serializes concurrent bidders

-- validations, all inside the lock:
--   status = 'live'
--   now() < ends_at
--   bidder_id != seller_id
--   amount >= current_price + min_increment
--   idempotency_key not already used

INSERT INTO bids (...) RETURNING id;

UPDATE auctions
   SET current_price_cents = $amount,
       current_winner_id   = $bidder,
       bid_count           = bid_count + 1,
       version             = version + 1,
       ends_at             = CASE WHEN ends_at - now() < interval '30 seconds'
                                  THEN now() + interval '30 seconds'   -- anti-snipe
                                  ELSE ends_at END
 WHERE id = $1;

INSERT INTO auction_events (auction_id, seq, type, payload) VALUES (...);

COMMIT;
```

Things this teaches, each of which is worth understanding properly:

- **`SELECT ... FOR UPDATE`** — why pessimistic locking is the right call here. Two people
  bidding ₹1000 at the same instant must not both win. Try removing the lock and running
  the concurrency test; you will see duplicate winners immediately.
- **Lock scope** — the lock is held for the whole transaction, so the transaction must stay
  short. No HTTP calls, no event publishing, no logging to an external service inside it.
- **Events are published *after* `COMMIT`, never inside the transaction.** If you broadcast
  inside and the transaction then rolls back, you have told every browser about a bid that
  does not exist.
- **Idempotency** — the client sends a UUID with each bid. A unique index on
  `(auction_id, idempotency_key)` means a retry after a network blip returns the original
  result instead of double-bidding.
- **Anti-sniping** — bids in the last 30 seconds extend the auction. Real behaviour, and it
  means `ends_at` is mutable, which has consequences for the closer in §6.

**Phase 2 extension: proxy bidding.** eBay-style maximum bids, where the server bids on your
behalf up to your limit. The logic is genuinely tricky (two proxies duelling must settle at
`second_highest + increment`) and it is an excellent pure-function unit-testing exercise.

---

## 5. Real-time transports

You will implement **both**, deliberately, because they teach different things.

### SSE — the public price ticker

`GET /api/auctions/:id/stream` → `text/event-stream`

- One-way, server → browser. Plain HTTP, so it passes through every proxy.
- `EventSource` reconnects on its own and automatically replays `Last-Event-ID`.
- Used for: anonymous or read-only viewers on an auction page. The large majority of traffic.
- Server side: a broker holding `map[auctionID]map[chan Event]struct{}`, each subscriber
  getting a buffered channel, plus a `http.Flusher` write loop and a heartbeat comment
  (`: ping\n\n`) every 15s so proxies don't time the connection out.

Gotchas you will hit and should: response buffering (must flush every event), the browser's
6-connections-per-origin limit on HTTP/1.1 (invisible on HTTP/2, which is why it bites only
in local dev), and the fact that `EventSource` cannot send custom headers.

### WebSocket — the authenticated interactive channel

`GET /ws` → upgrade

- Bidirectional. Used for: placing bids, outbid notifications, viewer-count presence,
  and the seller's dashboard.
- One connection per browser tab, multiplexed across auctions with explicit
  `subscribe` / `unsubscribe` messages, rather than one socket per auction.

Hub design, which is idiomatic Go and the reason this project suits the language:

```
Hub
 ├── register    chan *Client
 ├── unregister  chan *Client
 ├── broadcast   chan RoomMessage
 └── rooms       map[auctionID]map[*Client]struct{}

one goroutine owns the Hub and selects over those channels
  → the maps are never touched concurrently, so no mutex is needed

Client
 ├── readPump()   goroutine: reads frames, enforces size limit, resets read deadline
 ├── writePump()  goroutine: drains send chan, writes pings every 30s
 └── send         chan []byte, buffered (e.g. 64)
```

The detail that matters most: **what happens when `send` is full.** A client on bad wifi
cannot keep up; if you block on the send, you stall the whole hub goroutine and every other
user freezes. The fix is to drop the slow client — close its channel and unregister it, let
it reconnect and resync. That single decision is the difference between a toy and something
that survives load, and you should write a test that proves it.

### Reconnection and correctness

Both transports use the same protocol:

1. Client connects, sends `{type: "subscribe", auctionId, lastSeq}`.
2. Server replies with either a full snapshot (if the client is far behind or has no `seq`)
   or a replay of `auction_events` where `seq > lastSeq`.
3. Live events flow, each carrying its `seq`.
4. Client **drops any event with `seq <= lastSeen`** and, on a gap, requests a fresh snapshot.

This is how you avoid the classic bug where a reconnect shows a stale price for a few
seconds, or where an old buffered event overwrites a newer one.

### Event bus

Services publish domain events (`BidPlaced`, `AuctionExtended`, `AuctionEnded`,
`AuctionStarting`) to an in-process bus. The WS hub and the SSE broker are both subscribers.
Neither transport knows anything about bidding logic — that separation is what lets you add
Redis pub/sub in phase 5 by swapping one implementation.

---

## 6. The auction closer

An auction must end at `ends_at` even if nobody is looking at it. Three mechanisms,
layered, because each alone has a hole:

1. **Ticker goroutine** — every second, claim due auctions with
   `SELECT ... WHERE status='live' AND ends_at <= now() FOR UPDATE SKIP LOCKED LIMIT 100`.
   `SKIP LOCKED` is the trick that makes this safe with multiple instances: two workers never
   grab the same row, and neither blocks.
2. **Lazy close on read** — any request that loads an expired-but-still-`live` auction closes
   it first. This is what saves you on a free host that sleeps (see DEPLOYMENT.md).
3. **Per-auction `time.AfterFunc`** for auctions ending within the next minute, so the close
   lands on the exact second rather than up to a second late. Must be rescheduled whenever
   anti-sniping moves `ends_at`.

Closing determines the winner, checks the reserve price, writes the terminal event, and
broadcasts `AuctionEnded`.

---

## 7. Auth, and the WebSocket problem

Normal REST: `Authorization: Bearer <jwt>`, short-lived access token, refresh token in an
httpOnly cookie.

The browser `WebSocket` constructor **cannot set headers**, and `EventSource` can't either.
This trips up nearly everyone. Three options, and you should understand why you picked one:

| Option | Trade-off |
| --- | --- |
| Cookie-based auth on the upgrade | Simplest, but needs `SameSite=None; Secure` cross-origin and leaves you exposed to CSWSH unless you validate `Origin` |
| Token in the query string | Easy, but tokens leak into access logs |
| **Ticket: `POST /ws/ticket` returns a 30-second single-use token, passed as `?ticket=`** | One extra round trip, no leakage of a long-lived credential — **recommended** |

Regardless of choice, **always validate the `Origin` header on upgrade.** The browser same-origin
policy does not apply to WebSockets, so skipping this is a real vulnerability
(Cross-Site WebSocket Hijacking), not a theoretical one.

Also at this layer: per-user bid rate limiting (token bucket, e.g. 5 bids / 10s), a read
size limit on incoming frames, and a cap on connections per user.

---

## 8. API surface

```
POST   /api/auth/register
POST   /api/auth/login
POST   /api/auth/refresh
POST   /api/auth/logout

GET    /api/auctions                 ?status=live&cursor=&q=    (cursor pagination)
POST   /api/auctions                 (seller)
GET    /api/auctions/:id             full snapshot incl. current seq
GET    /api/auctions/:id/bids        recent bid history
POST   /api/auctions/:id/bids        ← the transaction in §4; Idempotency-Key header

GET    /api/auctions/:id/stream      SSE
GET    /ws                           WebSocket upgrade
POST   /ws/ticket                    short-lived WS auth ticket

GET    /api/me/bids
GET    /api/me/watchlist
GET    /healthz   /readyz   /metrics
```

**WebSocket message envelope** (both directions, discriminated union so TypeScript narrows cleanly):

```ts
// client → server
{ type: "subscribe",   auctionId: string, lastSeq?: number }
{ type: "unsubscribe", auctionId: string }
{ type: "place_bid",   auctionId: string, amountCents: number, idempotencyKey: string }
{ type: "ping" }

// server → client
{ type: "snapshot",    auctionId, seq, auction, recentBids }
{ type: "bid_placed",  auctionId, seq, amountCents, bidderName, bidCount, endsAt }
{ type: "outbid",      auctionId, seq, yourBid, currentPrice }
{ type: "extended",    auctionId, seq, endsAt }
{ type: "ended",       auctionId, seq, winnerName?, finalPrice, reserveMet }
{ type: "presence",    auctionId, viewers }
{ type: "error",       code, message, requestId }
```

Keep these types in one place and generate the TypeScript from the Go structs
(`tygo` or hand-maintained — at this size, hand-maintained is honestly fine).

---

## 9. Frontend structure

```
app/
  (marketing)/page.tsx            landing, server component
  auctions/page.tsx               catalogue, server-rendered + TanStack Query hydration
  auctions/[id]/page.tsx          server-fetched snapshot, live client child
  sell/page.tsx                   create auction
  me/page.tsx                     my bids, watchlist
components/
  auction/LiveBidPanel.tsx        'use client' — the real-time surface
  auction/CountdownTimer.tsx      server-time-offset aware (see below)
  auction/BidHistory.tsx
lib/realtime/
  useAuctionStream.ts             EventSource hook + reconnect
  useAuctionSocket.ts             WebSocket hook, exponential backoff + jitter
  connection-store.ts             shared socket across components
```

Three frontend details worth getting right:

- **Clock skew.** Never count down against the client's clock. The snapshot includes
  `serverTime`; compute an offset once and render every countdown against
  `Date.now() + offset`. Otherwise users with a skewed clock see the wrong timer.
- **Optimistic bids.** Show the bid as pending immediately, reconcile when the
  `bid_placed` event with your `idempotencyKey` arrives, roll back on error.
- **Reconnect backoff with jitter.** If the backend restarts, every client reconnecting at
  exactly 1s, 2s, 4s creates a thundering herd that knocks it over again. Randomise.

---

## 10. Testing

| Layer | What |
| --- | --- |
| Unit | Bid validation, proxy-bid resolution, state machine transitions — pure functions, no DB |
| Integration | Real Postgres via testcontainers; migrations run per suite |
| **Concurrency** | 100 goroutines bidding on one auction → assert exactly one winner, monotonic price, `bid_count` matches rows. **The most valuable test in the project.** |
| Transport | Real WS client: connect, subscribe, bid, assert broadcast; kill connection mid-stream and assert replay-from-seq is correct |
| Load | `k6` or `vegeta`: 1k idle SSE subscribers + 50 bidders/sec; watch goroutine count and heap for leaks |

Run the Go suite with `-race` always. For a project that is fundamentally about concurrency,
the race detector is not optional.

---

## 11. Things to deliberately not do in v1

Worth writing down so scope doesn't creep: no payments, no image uploads to S3 (use URLs),
no email delivery (log it), no search engine (Postgres `ILIKE` is fine), no Kubernetes,
no microservices. Every one of those is a separate project; folding them in now means you
finish none of it.
