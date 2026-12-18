# Live Auction

**Live at [live-auction-alpha.vercel.app](https://live-auction-alpha.vercel.app)** —
the backend sleeps when idle, so the first load may take 30–60 seconds.

A real-time auction platform. Sellers list items with a closing time, buyers bid, and
every connected viewer sees the price move within milliseconds.

Go backend, Next.js frontend, Postgres. Built to learn the parts of backend work that
only show up under concurrency: row locking, connection fan-out, backpressure, and
reconnection that stays correct.

```
make up && make seed    # Postgres, Redis, and twelve demo lots
make api                # API on :8080
make web                # UI on :3000
```

---

## What it does

- **Bidding that cannot double-sell.** Every bid takes a row lock before it validates,
  so two people bidding the same amount at the same instant cannot both win.
- **Live prices over two transports.** Signed-in users get a WebSocket; anonymous
  visitors get Server-Sent Events. Both see the same events, in order.
- **Auctions that run themselves.** They go live at their start time and close at their
  end time with nobody watching, determine a winner, and honour a reserve price.
- **Anti-sniping.** A bid in the final 30 seconds pushes the close out by 30 seconds, so
  an auction cannot be won by being last rather than highest.
- **Reconnection that catches up.** Every event carries a sequence number; a client that
  drops replays exactly what it missed, or takes a fresh snapshot if it is too far
  behind.

## Stack

| | |
| --- | --- |
| Backend | Go, chi, pgx, sqlc, coder/websocket |
| Frontend | Next.js App Router, TypeScript, Tailwind, TanStack Query, Zustand |
| Database | Postgres 16, golang-migrate |
| Ops | Prometheus metrics, pprof, Docker (distroless), GitHub Actions |

No ORM: queries are hand-written SQL, with sqlc generating the Go. The point was to
learn SQL and row locking, which an ORM hides.

---

## How a bid works

This is the centre of the system, and everything else is arranged around it.

```
BEGIN
  SELECT ... FROM auctions WHERE id = $1 FOR UPDATE   -- serialises bidders
  check the idempotency key, under the lock
  validate: live, not ended, not the seller, clears the minimum
  INSERT the bid, allocate the next sequence number
  UPDATE the auction, extending ends_at if we are inside the final 30s
  INSERT the event that reconnecting clients will replay
COMMIT
                                                      -- only now, publish
```

Three rules hold it together, and breaking any of them produces a bug that stays
invisible until the system is busy:

1. **The lock comes first.** Without `FOR UPDATE`, concurrent bidders both read the same
   price and both win. There is a test that fails if the lock is removed.
2. **Nothing is published before the commit.** A broadcast from inside the transaction
   announces a bid that a rollback then erases.
3. **Nothing blocks on a slow client.** A connection that cannot keep up is dropped and
   reconnects. Waiting on it would stall delivery for everybody else.

## Architecture

```
  Next.js  ──REST──────────────▶  Go API  ──▶  Postgres
     │                              │
     ├──WebSocket (signed in)──▶  Hub ─┐
     └──SSE (anonymous)────────▶  Bus ─┴─▶ one Publisher, so both
                                             transports see every event
```

The hub keeps every connection map inside a single goroutine and is driven by channels,
so there is no lock in it at all. A `Publisher` fans each committed change out to both
the hub and the SSE bus, which is what stops a bid placed over a socket from being
invisible to anonymous viewers.

Longer write-ups live in [`docs/`](docs/): [ARCHITECTURE](docs/ARCHITECTURE.md) for the
backend and the wire protocol, [FRONTEND](docs/FRONTEND.md) for the design system and
client architecture, [TESTING](docs/TESTING.md), and [DEPLOYMENT](docs/DEPLOYMENT.md).

---

## Running it

Needs Docker, Go 1.26+, Node 22+, pnpm, `golang-migrate` and `sqlc`.

```
make up          # Postgres and Redis
make migrate-up  # schema
make seed        # twelve demo lots, re-runnable to refresh their schedules
make api         # :8080
make web         # :3000
```

Seeded accounts cannot sign in — register through the UI to get one. Then open two
browsers as different users and bid against each other; that is when it is worth
looking at.

### Tests

```
make test        # full suite against liveauction_test, never your dev data
make test-unit   # the pure tests, no database needed
```

Database-backed tests refuse to run against anything whose name does not end in
`_test`, because they create and delete rows by the hundred.

### Load tests

```
make api-test                    # API on :8081 against the test database
k6 run loadtest/mixed.js
```

Baselines are in [`loadtest/RESULTS.md`](loadtest/RESULTS.md): 468 concurrent clients,
229k events delivered, goroutines returning to baseline afterwards.

---

## Known limitations

Worth stating plainly rather than discovering:

- **One instance only.** The event bus is in-process, so a second instance would not see
  the first's events. Swapping it for Redis pub/sub is the next piece of work.
- **No image uploads.** Listings carry a URL. Images render unoptimized so the browser
  fetches them directly rather than the server proxying arbitrary hosts.
- **No payments.** The auction ends and names a winner; nothing settles.
- **Free-tier latency.** The backend sleeps after inactivity, so the first request after
  a quiet spell takes 30–60 seconds. Auctions still close correctly — anything that
  expired while the process was asleep is settled the moment someone looks at it.
- **Vercel preview deployments cannot open sockets.** They get random subdomains and the
  WebSocket origin check is an exact allow-list.

## Deploying

See [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md). It runs on free tiers: Neon for Postgres,
Render for the API, Vercel for the frontend.
