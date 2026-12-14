# AGENTS.md — rules for this repository

Read this before writing any code in this repo.

This is a real-time auction platform: Go backend, Next.js + TypeScript frontend, Postgres.
Full design lives in `docs/ARCHITECTURE.md`, `docs/FRONTEND.md`, and `docs/DEPLOYMENT.md`.
Work is split into phases; each phase has an exact spec in `docs/phases/PHASE-N.md`.

**Implement only the phase you were asked to implement.** Do not build ahead. If a phase
spec seems to need something from a later phase, stub it and say so in your summary.

---

## 1. Non-negotiable rules

These exist because breaking them produces bugs that are invisible until the system is under
load. Do not "improve" any of them. If a task appears to require violating one, stop and
report the conflict instead of proceeding.

### Backend

1. **Money is `int64` cents. Never `float64`, never `float32`, never `decimal` strings in Go.**
   Database columns are `bigint`. Format to currency only at the UI layer.

2. **Publish events only AFTER the database transaction commits.** Never inside the
   transaction, never in a `defer` that runs before commit. If a broadcast happens and the
   transaction then rolls back, every browser is told about a bid that does not exist.

3. **The bid path must hold a row lock.** `SELECT ... FROM auctions WHERE id = $1 FOR UPDATE`
   before any validation. Without it, two simultaneous bids both win. Do not replace it with
   optimistic locking, a version check, or an application-level mutex.

4. **Never block on a client's send channel.** If a WebSocket or SSE client's buffered
   channel is full, drop that client: close its channel, unregister it, let it reconnect.
   Blocking stalls the hub goroutine and freezes every other user.

5. **Validate the `Origin` header on WebSocket upgrade.** Same-origin policy does not apply
   to WebSockets. Skipping this is Cross-Site WebSocket Hijacking, a real vulnerability.

6. **Every auction event carries a monotonic `seq`,** allocated inside the same transaction
   as the change it describes. Clients use it to drop stale events and detect gaps.

7. **Transactions stay short.** No HTTP calls, no event publishing, no external logging, no
   `time.Sleep` between `BEGIN` and `COMMIT`.

8. **Always propagate `context.Context`** as the first parameter, down to every DB call.
   Never `context.Background()` inside a request path.

### Frontend

9. **Real-time events patch the TanStack Query cache via `setQueryData`.** They never trigger
   a refetch, and components never hold their own copy of auction state in `useState`.

10. **One WebSocket for the entire app**, owned by `lib/realtime/socket-manager.ts`.
    Components never construct a `WebSocket` directly.

11. **Never proxy WebSocket or SSE through a Next.js route handler.** The browser connects
    directly to the Go backend.

12. **Every changing number uses the mono font with `tabular-nums`.** Otherwise the layout
    jitters on every update.

13. **Per-event animations use only `transform` and `opacity`.** Never animate `box-shadow`,
    `filter`, `width`, `height`, or `top`/`left` — they repaint every frame.

14. **Honour `prefers-reduced-motion`** in every component that animates.

---

## 2. Stack — do not substitute

| Layer | Required |
| --- | --- |
| Go | 1.23+ |
| Router | `github.com/go-chi/chi/v5` |
| WebSocket | `github.com/coder/websocket` |
| Postgres driver | `github.com/jackc/pgx/v5` |
| Queries | `sqlc` — write SQL in `backend/internal/db/queries/`, generate Go |
| Migrations | `golang-migrate`, plain `.sql` in `backend/migrations/` |
| Logging | stdlib `log/slog`, JSON handler |
| Frontend | Next.js App Router, TypeScript strict, Tailwind v4, shadcn/ui |
| Server state | TanStack Query v5 |
| Client state | Zustand |
| Animation | `motion`, plus `number-flow` for digits |

**Do not add a dependency that is not listed here or in the phase spec.** No ORM (no GORM,
no Ent, no Prisma). No CSS-in-JS runtime. No WebSocket wrapper library — the native API is
the point. If you believe a dependency is genuinely required, say so in your summary and
leave a `TODO`, rather than adding it.

---

## 3. Layout

```
backend/
  cmd/api/main.go              entrypoint only: config, wiring, graceful shutdown
  internal/
    auction/                   domain logic, no HTTP, no SQL strings
    bid/                       the bid transaction
    user/                      auth
    realtime/                  hub, SSE broker, protocol types, event bus
    httpapi/                   handlers, middleware, routing, DTOs
    db/                        sqlc output, migrations runner, pool
    config/                    env parsing
  migrations/
frontend/
  app/ components/ lib/        see docs/FRONTEND.md §2.2
docs/
  phases/PHASE-N.md            the spec you implement against
```

Go module path is `liveauction`. Import as `liveauction/internal/...`.

**Dependency direction:** `httpapi` → `auction`/`bid`/`user` → `db`. Domain packages never
import `httpapi`. Nothing imports `cmd`.

---

## 4. Conventions

**Go**

- Errors: wrap with context, `fmt.Errorf("place bid: %w", err)`. Never swallow. Never
  `panic` outside `main`.
- Domain errors are sentinel values (`var ErrBidTooLow = errors.New(...)`) in the domain
  package, mapped to HTTP status codes in `httpapi`. Domain code must not know about
  status codes.
- Exported identifiers get doc comments. Unexported ones usually don't need them.
- Table-driven tests. Run with `-race` always.
- No global mutable state except the logger.

**TypeScript**

- `strict: true`. **No `any`.** Use `unknown` plus narrowing where a type is genuinely open.
- Discriminated unions for protocol messages; narrow on `type`, and handle every case.
- Server components by default; add `'use client'` only where the phase spec says to.
- Named exports, except Next.js pages and layouts which must be default.

**SQL**

- Migrations are append-only. **Never edit a migration that already exists** — add a new one.
- Every migration has a matching `.down.sql`.
- Index anything used in a `WHERE` or `ORDER BY` on a hot path.

**Commits** — conventional style, scoped to the phase: `feat(bid): add FOR UPDATE bid transaction`.

---

## 5. Protocol

`backend/internal/realtime/protocol.go` and `frontend/lib/types/protocol.ts` describe the
same wire format and **must stay in sync**. If you change one, change the other in the same
change, and call it out prominently in your summary.

Field names on the wire are `camelCase`. Timestamps are RFC3339 strings. Amounts are integer
cents named `...Cents`.

---

## 6. Definition of done

A phase is complete when:

- Every acceptance criterion in `docs/phases/PHASE-N.md` is demonstrably met.
- `cd backend && go build ./... && go vet ./... && go test -race ./...` passes.
- `cd frontend && pnpm build && pnpm lint` passes with no TypeScript errors.
- No `TODO` left that the phase spec asked you to complete.
- No secrets committed. Config comes from env; `.env.example` is updated.

## 7. Reporting back

End with a short summary stating: what you built, any rule above you came close to
violating and how you avoided it, anything you stubbed, and anything in the spec that was
ambiguous or wrong. **Do not claim a criterion passes without having run it.** If you could
not verify something, say so plainly.
