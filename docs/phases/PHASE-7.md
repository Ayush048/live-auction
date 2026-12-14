# Phase 7 — Deploy and extensions

**Goal:** the app is live on a public URL, free, and the polish pass is done. Then optional
extensions, ordered by learning value.

**Prerequisite:** Phase 6 complete.

Read `AGENTS.md` and `docs/DEPLOYMENT.md` first.

---

## Part A — Deployment (required)

### 1. Database

- Create a Neon project; copy the pooled connection string.
- Run migrations against it. Verify `SELECT 1` from local.
- `DATABASE_URL` as a secret, never committed.

### 2. Backend

Render free web service (or Cloud Run — see `docs/DEPLOYMENT.md` for the trade-off).

- Deploy from the `backend/Dockerfile` built in Phase 6.
- Env: `DATABASE_URL`, `JWT_SECRET` (32+ bytes, generated fresh — **not** the dev value),
  `ALLOWED_ORIGINS` (the Vercel domain plus `http://localhost:3000`), `ENV=prod`,
  `PPROF_ENABLED=false`.
- Health check path `/healthz`.

### 3. Frontend

- Vercel, root directory `frontend`.
- `NEXT_PUBLIC_API_URL` → the backend URL.
- Verify the production build locally first (`pnpm build && pnpm start`).

### 4. Cross-origin configuration

The part that reliably eats an evening:

- CORS: explicit origin (**not `*`** once credentials are involved),
  `Access-Control-Allow-Credentials: true`, and `OPTIONS` preflight handled.
- Refresh cookie: `SameSite=None; Secure; HttpOnly` in production. With `Lax`, login appears
  to work and refresh silently fails — if you see exactly that symptom, this is the cause.
- WebSocket `Origin` allow-list includes the production domain. Vercel preview deployments
  get random subdomains, so either allow a regex or accept that previews cannot connect.
- Confirm `wss://` (not `ws://`) in production; a mixed-content socket is blocked silently.

### 5. Free-tier reality

- Confirm the **lazy close on read** path works after a sleep: let the instance idle 20+
  minutes with an auction due, then load it. It must close correctly on that first request.
- Optionally add a GitHub Actions scheduled workflow pinging `/healthz` every 10 minutes.
  Note in the README that this consumes free instance-hours.
- If using Cloud Run: **set a budget alert before the first deploy**, not after.

### 6. Polish

- Landing page: ambient glow, grid, a live auction card as the hero, actually connected.
- `README.md` at the repo root: what it is, a screenshot or short GIF, the stack, the
  architecture diagram, local setup, and an honest "known limitations on free tier" section.
- Page transitions, loading skeletons matching the panel shapes, empty states, and a 404.
- Open Graph image and metadata, so shared links look right.

### Acceptance criteria for Part A

1. The app is reachable on a public HTTPS URL.
2. Register, log in, bid, and see a live update from a **second device on a different
   network**.
3. WebSocket connects over `wss://`; SSE streams.
4. Refresh survives a page reload in production (the cookie is configured correctly).
5. After a cold start, the first request succeeds and any due auction closes correctly.
6. No secrets in the repository; `git log -p | grep -i secret` is clean.
7. Lighthouse: performance > 90, accessibility > 95 on the catalogue page.
8. The README is sufficient for someone else to run it locally from scratch.

---

## Part B — Extensions (optional, pick by interest)

Ordered by how much they teach. Each is self-contained; do them one at a time, and treat
each as its own mini-phase with its own acceptance criteria.

### 1. Proxy / maximum bidding — hardest logic, highest value

eBay-style: a bidder sets a maximum, and the server bids on their behalf in increments.

- New table `proxy_bids(auction_id, bidder_id, max_cents, created_at)`.
- On any new bid, resolve all proxies inside the same locked transaction.
- **The settling rule**: when two proxies compete, the winner's effective price is
  `min(winner_max, loser_max + increment)` — not the winner's maximum.
- Edge cases to test explicitly: equal maxima (earlier bidder wins at their max), a new
  proxy below the current price, a proxy that is immediately outbid by another proxy, and a
  chain of three proxies resolving in one transaction.
- Extract the resolution as a **pure function** and unit-test it exhaustively with table
  tests. It is the best pure-logic exercise in the project.

### 2. Redis pub/sub — makes horizontal scaling real

The in-process bus means a bid on instance A is invisible to clients on instance B.

- Implement `Bus` over Redis pub/sub, selected by config. **The interface does not change** —
  that is the payoff of Phase 2's design.
- Run two instances behind a load balancer and confirm cross-instance broadcast.
- Presence counts now need Redis too, since each instance only knows its own clients.
- Note the new failure mode: Redis pub/sub is fire-and-forget, so a brief Redis outage drops
  events. The `seq` tracking already recovers clients on their next message — confirm this.

### 3. Postgres `LISTEN`/`NOTIFY` — the same thing without Redis

- A third `Bus` implementation using `pgx`'s `LISTEN` support.
- Compare with Redis: one fewer service, but a dedicated connection per listener and an
  8KB payload limit, so you publish a `seq` and let clients fetch rather than sending the
  full payload.
- Write up the comparison. Articulating the trade-off is the actual deliverable.

### 4. Outbox pattern — no lost events

Currently a crash between `COMMIT` and `Publish` loses an event forever.

- Write the event to an `outbox` table **inside** the bid transaction.
- A relay worker polls with `FOR UPDATE SKIP LOCKED` and publishes, marking rows sent.
- Delivery becomes at-least-once, which is why `seq`-based deduplication on the client was
  required from the start.

### 5. Price history chart

- `auction_events` already holds every bid, so no new storage is needed.
- Recharts line chart, updating live from the same event stream.
- Styled to the design system: cyan line, soft gradient fill, mono axis labels.

### 6. Image uploads

- Presigned PUT URLs to S3 or Cloudflare R2 (R2 has a free tier).
- Validate content type and size limits server-side; never trust the client.
- Client-side resize before upload.

### 7. Watchlist and notifications

- The `watchlist` table from the schema.
- Browser notifications via the Notifications API when a watched auction enters its final
  minute.
- Requires the socket to stay connected while backgrounded — interacts with the
  `document.hidden` pause logic from Phase 4, which is the interesting part.

---

## Do not

- Do not start Part B before Part A is deployed and working.
- Do not do more than one extension at a time.
- Do not add payments. It is a regulated, high-stakes domain and a separate project.
- Do not commit any production secret.
- Do not load-test the deployed free-tier instance.
