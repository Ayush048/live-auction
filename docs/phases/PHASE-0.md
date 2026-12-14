# Phase 0 — Foundations

**Goal:** both halves of the stack run, talk to each other, and shut down cleanly. No domain
logic yet.

**Prerequisites:** Docker running. Go 1.23+ installed (`brew install go` — it is not on this
machine yet). Node 22+ and pnpm.

Read `AGENTS.md` first.

---

## Tasks

### 1. Repo scaffolding

Create at the repo root:

- `docker-compose.yml` — `postgres:16` (port 5432, db `liveauction`, user `liveauction`,
  password from env with a dev default) and `redis:7` (port 6379). Named volume for
  Postgres. Healthcheck on both.
- `Makefile` with targets: `up`, `down`, `migrate-up`, `migrate-down`, `api` (runs the Go
  server), `web` (runs Next.js), `test`, `lint`.
- `.env.example` with every variable the app reads. `.gitignore` covering `.env`,
  `node_modules`, Go build output, `.next`.

### 2. Go server

- `cd backend && go mod init liveauction`.
- Add: `go-chi/chi/v5`, `jackc/pgx/v5`.
- `internal/config/config.go` — load from env into a `Config` struct:
  `Port`, `DatabaseURL`, `AllowedOrigins []string`, `Env` (`dev`/`prod`).
  Fail fast with a clear error on a missing required var.
- `internal/db/pool.go` — `pgxpool` constructor taking a `context.Context` and URL, with a
  connection timeout and a `Ping` to verify.
- `cmd/api/main.go`:
  - `slog` JSON logger, level from env.
  - chi router with middleware: `RequestID`, `RealIP`, `Recoverer`, a request logger,
    and CORS allowing `AllowedOrigins` with credentials.
  - `GET /healthz` → `200 {"status":"ok"}`, no DB check.
  - `GET /readyz` → pings the DB, `200` or `503 {"status":"unavailable"}`.
  - **Graceful shutdown**: `signal.NotifyContext` on `SIGINT`/`SIGTERM`, then
    `srv.Shutdown(ctx)` with a 10s timeout, then close the pool. Log each step.

### 3. Next.js app

- `pnpm create next-app frontend` — TypeScript, App Router, Tailwind, ESLint, no `src/`.
- `tsconfig.json`: `"strict": true`.
- `.env.local.example` with `NEXT_PUBLIC_API_URL=http://localhost:8080`.
- `lib/api/client.ts` — a typed `fetch` wrapper: base URL from env, JSON parsing,
  `credentials: 'include'`, and a thrown `ApiError` carrying status and parsed body.
- `app/page.tsx` — a **server component** that calls `/healthz` and renders the result.
  Must not crash the page when the backend is down; render a clear "backend unreachable"
  state instead.

### 4. Design foundation

Implement the tokens and background effects from `docs/FRONTEND.md` §1.2–1.4. These come
first because everything built later sits inside them.

- `app/globals.css` — the full `@theme` block from FRONTEND §1.2, verbatim.
- Fonts: Geist Sans and Geist Mono via `next/font`, exposed as CSS variables.
- `components/fx/AmbientGlow.tsx` — fixed, full-viewport, soft cyan→violet radial gradient
  at ~6% opacity. `pointer-events: none`, `aria-hidden`.
- `components/fx/GridSubstrate.tsx` — 32px dot grid at ~4% opacity, radial-mask faded at the
  edges. `pointer-events: none`, `aria-hidden`.
- `components/fx/GrainOverlay.tsx` — SVG `feTurbulence` noise at 3% opacity, fixed.
  `pointer-events: none`, `aria-hidden`.
- `components/fx/EdgeLitPanel.tsx` — the standard card: `bg-surface`, 1px border, rounded,
  and a `::before` top edge of `linear-gradient(90deg, transparent, accent/40%, transparent)`.
  Props: `children`, `className`, `glow?: 'none' | 'subtle' | 'strong'`.
- Mount the three effect layers in `app/layout.tsx`, behind the content.

---

## Acceptance criteria

Each must be verified by actually running it.

1. `make up` starts Postgres and Redis; both report healthy.
2. `make api` serves `GET /healthz` → `200 {"status":"ok"}`.
3. `GET /readyz` returns `200` with Postgres up, and `503` after `docker compose stop postgres`.
4. `Ctrl-C` on the API logs shutdown steps and exits `0` within 10s — it does not die instantly
   or hang.
5. `make web` serves `http://localhost:3000` showing the health result fetched from Go.
6. With the backend stopped, the page renders a "backend unreachable" state rather than an
   error page.
7. The page visibly shows the dark theme with ambient glow, grid, and grain.
8. `cd backend && go build ./... && go vet ./...` clean.
9. `cd frontend && pnpm build && pnpm lint` clean, no TS errors.

---

## Do not

- Do not create any auction, bid, or user tables yet — that is Phase 1.
- Do not add authentication — that is Phase 3.
- Do not add WebSocket or SSE code — Phases 2 and 4.
- Do not install Redis client libraries yet; the container runs but is unused until Phase 7.
- Do not use `context.Background()` anywhere in a request path.

---

## Notes

The ambient effects are easy to overdo. Each layer should be barely perceptible on its own;
the combined result should read as "deep, textured dark" and never as "busy". If any single
layer is obvious when you toggle it, lower its opacity.
