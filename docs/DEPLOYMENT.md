# Deployment — can this run for free?

**Short answer: yes, $0 is achievable for a learning/portfolio project, with real caveats
that matter more for this app than for most.**

Free tiers change often — treat the specifics below as "check before you commit", not gospel.
The shape of the recommendation is stable even when the numbers move.

---

## The recommended free stack

| Piece | Host | Notes |
| --- | --- | --- |
| Frontend (Next.js) | **Vercel Hobby** | Free, zero-config, generous for a portfolio app. Hobby is non-commercial only. |
| Backend (Go) | **Render free web service** or **Google Cloud Run** | See comparison below |
| Postgres | **Neon free tier** | Serverless Postgres, scales to zero, branching is genuinely useful |
| Redis (phase 5 only) | **Upstash free tier** | Per-command pricing with a free daily allowance |
| Container registry / CI | **GitHub Actions free tier** | Plenty for build + test on a private repo |

Everything is free indefinitely, not a trial.

---

## Backend host: the one real decision

A WebSocket app has an awkward relationship with free hosting, because free tiers are
designed around requests that finish quickly and instances that sleep when idle.

**Render (free web service)**
- Dead simple: point it at the repo, it builds the Dockerfile.
- Supports WebSocket and SSE on the free tier.
- **Sleeps after ~15 minutes of inactivity**, and a cold start takes roughly 30–60 seconds.
- One instance, limited RAM. Fine — this design assumes a single instance until phase 5.

**Google Cloud Run**
- Scale-to-zero, generous always-free request and CPU allowance.
- Supports WebSocket, but a connection is billed as a long request, and the request timeout
  caps connection lifetime (configurable, up to 60 minutes) — so clients must reconnect
  periodically. Your reconnect-with-`lastSeq` logic makes that a non-event, which is a nice
  validation of the design.
- Needs a credit card on file and more setup than Render.

**Fly.io / Railway** — both nice platforms, but neither has a genuinely permanent free tier
anymore (trial credits, then pay-as-you-go). Worth knowing; not worth depending on.

**Start with Render.** Move to Cloud Run if sleeping becomes annoying.

---

## The three caveats that actually bite

### 1. Sleeping instances break scheduled endings

This is the big one, and it is specific to auctions. If the backend sleeps and an auction's
`ends_at` passes, the closer goroutine is not running, so the auction does not close.

This is exactly why `ARCHITECTURE.md §6` specifies **lazy close on read** as a second
mechanism. Whenever anything loads an expired-but-`live` auction, it closes it first. So the
auction closes the moment anyone looks at it, and the state is never wrong from the user's
point of view — it is only late when nobody is watching, which nobody can observe.

If you want it tighter, add a free external cron (GitHub Actions scheduled workflow or
cron-job.org) hitting `/healthz` every 10 minutes to keep the instance awake. Note that this
burns your free instance-hours budget, so it is a trade, not a free win.

### 2. Cold starts drop connections

After a sleep, the first visitor waits 30–60 seconds and all previous WebSocket and SSE
connections were severed. Mitigations: reconnect backoff with jitter on the client (phase 4,
already planned), and a connection-status indicator so the user sees "reconnecting…" rather
than a frozen page. Honestly, for a learning project this is acceptable.

### 3. One instance means the in-process event bus works — until it doesn't

The whole design assumes a single backend process, which is what makes an in-memory hub
correct. The moment you scale to two instances, a bid on instance A is invisible to clients
connected to instance B. That is what phase 7's Redis pub/sub swap is for. On free tiers you
will never hit this accidentally, because you only get one instance — which is convenient,
but means you should add Redis deliberately as a learning exercise rather than waiting for a
bug to force it.

---

## Cross-origin configuration

Frontend on `yourapp.vercel.app`, backend on `yourapp.onrender.com` means every request is
cross-origin. Three things to get right, all of which will cost you an evening if you don't:

- **CORS** on the Go server: explicit allowed origin (not `*` once credentials are involved),
  `Access-Control-Allow-Credentials: true`.
- **Cookies**: refresh token cookie needs `SameSite=None; Secure; HttpOnly` to survive
  cross-site. `SameSite=Lax` silently will not be sent, and the symptom (login works, refresh
  doesn't) is confusing.
- **`Origin` validation on the WebSocket upgrade** — allow-list your Vercel domain and
  `localhost` for dev. Preview deployments get random subdomains, so either allow-list a
  regex or just test against production.

A simpler alternative: put both behind one domain with the backend on `api.yourdomain.com`.
A domain costs ~₹900/year, which is the one place spending a little makes life notably easier.

---

## Keeping cost at zero: the watch-outs

- Neon free tier suspends after inactivity and has a storage cap — fine here, but the first
  query after a suspend is slow.
- Vercel Hobby prohibits commercial use. Fine for learning and portfolio.
- Cloud Run requires a billing account; **set a budget alert at ₹100** so a runaway loop or a
  load test pointed at production cannot surprise you. Do this before your first deploy, not after.
- Don't run `k6` load tests against free-tier production. Load test locally.

---

## What I'd actually do

Develop entirely locally with `docker compose` (Postgres + Redis), which costs nothing and is
faster to iterate on. Deploy once at the end of phase 2, so you hit the CORS and cookie
problems early while the app is small, then redeploy at each subsequent phase. That ordering
means deployment is never a scary big-bang at the end.
