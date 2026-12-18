# Live Auction — Frontend Architecture & Design System

Companion to `ARCHITECTURE.md` (which covers the backend and the wire protocol) and
`ROADMAP.md` (phasing). This doc covers how the Next.js app is structured, how real-time
data flows through the UI, and the visual language.

The target aesthetic: **a trading terminal from a near-future city.** Dark, precise,
instrument-like. Numbers are the hero. Motion communicates state change, never decoration.

The hard part of a futuristic UI is not making it look cool once — it's keeping it readable
while twelve numbers update every second. Most of the rules below exist to protect that.

---

# Part 1 — Design direction

## 1.1 The three rules

Everything else follows from these, and when a decision feels ambiguous, come back here.

**One accent carries the system.** Cyan is the interactive/live colour. Violet is a secondary
used only for gradients and ambient glow. Every additional hue dilutes the identity — the
moment you have five accent colours, nothing reads as important. Semantic colours (up, down,
warning) are the exception, because they carry meaning rather than style.

**Glow replaces shadow.** On a near-black canvas, drop shadows are invisible. Elevation is
communicated by a coloured outer glow plus a 1px top edge highlight — the way a lit panel
looks, not the way a paper card looks. This single substitution does more for a futuristic
feel than any other decision.

**Motion must mean something.** Every animation maps to a state change: price moved, you were
outbid, time was extended, connection dropped. Nothing animates on load just to be pretty.
This is also what keeps the UI from feeling frantic when the auction is busy.

## 1.2 Colour tokens

Defined in OKLCH, which Tailwind v4 uses natively and which keeps perceived lightness
consistent across hues (a real problem with HSL when you have cyan and violet side by side).

```css
@theme {
  /* Canvas — near-black with a cool blue cast, never pure #000 */
  --color-bg-base:      oklch(0.15 0.015 265);  /* page background       */
  --color-bg-surface:   oklch(0.19 0.018 265);  /* cards, panels         */
  --color-bg-raised:    oklch(0.23 0.020 265);  /* inputs, hover states  */
  --color-bg-overlay:   oklch(0.17 0.020 265);  /* modals, popovers      */

  /* Borders — low contrast, the glow does the separating */
  --color-border:       oklch(0.28 0.025 265);
  --color-border-bright:oklch(0.38 0.040 265);  /* hover / focus         */

  /* Text */
  --color-text-primary:   oklch(0.97 0.005 265);
  --color-text-secondary: oklch(0.72 0.015 265);
  /* Not dimmer than this: below ~0.62 it falls under 4.5:1 against bg-raised. */
  --color-text-muted:     oklch(0.62 0.018 265);

  /* Accent — cyan. Interactive, live, "now". */
  --color-accent:        oklch(0.78 0.14 195);
  --color-accent-bright: oklch(0.86 0.16 195);  /* glow core             */
  --color-accent-dim:    oklch(0.45 0.09 195);  /* borders, rings        */

  /* Secondary — violet. Gradients and ambient only. Never a button. */
  --color-violet:        oklch(0.65 0.19 295);

  /* Semantic */
  --color-up:      oklch(0.80 0.17 155);  /* price rose, bid accepted    */
  --color-down:    oklch(0.70 0.19 15);   /* outbid, error, rejected     */
  --color-warn:    oklch(0.82 0.16 75);   /* ending soon, reconnecting   */
}
```

Dark-only is a deliberate choice. A light theme for this app would cost real effort (the
entire glow system has to be rethought as shadows) and buy nothing for a portfolio piece.
Ship dark, say so.

## 1.3 Typography

```
UI / prose:  Geist Sans      (ships with Next.js, clean and neutral)
Numerals:    Geist Mono      (tabular figures)
```

**Every number that changes uses the mono font with `font-variant-numeric: tabular-nums`.**
Without tabular figures, a price ticking from ₹1,199 to ₹1,200 makes the whole row shift
horizontally, and at one update per second that jitter is genuinely unpleasant. This one CSS
property is the difference between "live data" and "broken page".

Scale: 12 / 14 / 16 / 20 / 28 / 40 / 56px. Current price gets 56px mono. Labels get 12px
uppercase with `letter-spacing: 0.08em` — the HUD-label look, used sparingly.

## 1.4 The futuristic devices

Six techniques, each cheap to implement. Use two or three per screen, not all six — that's
the line between "designed" and "a demo of CSS effects".

**Edge-lit panels.** A card is `bg-surface` + 1px border + a `::before` top edge of
`linear-gradient(90deg, transparent, accent/40%, transparent)`. Reads as a lit panel.

**Ambient radial glow.** A large, very soft radial gradient (cyan→violet, ~6% opacity)
behind the page's focal area, fixed and blurred. Stops the background feeling like a flat
void, which is the most common failure mode of dark UI.

**Grid substrate.** A 32px dot or line grid at ~4% opacity, masked with a radial fade so it
vanishes toward the edges. Technical texture without noise.

**Film grain.** An SVG `feTurbulence` noise overlay at 3% opacity, fixed, `pointer-events:
none`. Counteracts gradient banding, which is very visible on dark backgrounds, and adds
material quality. Nearly invisible on its own; conspicuously missing if removed.

**HUD corner brackets.** Small L-shaped corner marks on the live auction panel only — four
absolutely-positioned 12px elements with two borders each. Instrument framing. Used once per
screen, maximum, or it becomes a costume.

**Conic border sweep.** The live auction card gets a slowly rotating conic-gradient border
(8s, `@property --angle` for a GPU-friendly animation). Reserved exclusively for the
currently-live auction — it is the signal that something is happening right now, so it must
not appear anywhere else.

## 1.5 Motion

```
instant   100ms   hover, focus, button press
quick     180ms   enter/exit, tooltips           ease-out
standard  280ms   panels, modals, layout         cubic-bezier(0.22, 1, 0.36, 1)
slow      600ms   price flash decay, glow fade
ambient   8s      conic sweep, background drift   linear, infinite
```

| Event | Treatment |
| --- | --- |
| Price increases | Digits roll upward; cyan flash on the panel decaying over 600ms; glow briefly intensifies |
| You are outbid | 2px horizontal shake (120ms), border flashes `--color-down`, toast |
| Your bid accepted | Green pulse from the button outward, confetti-free |
| Auction extended | Timer scales to 1.08 and back, switches to `--color-warn` for 2s |
| Under 60s remaining | Timer pulses once per second, amber, and the pulse is the *only* thing moving |
| Connection lost | Status dot red, live panel desaturates to 60% with a subtle blur |
| New bid in feed | Row slides in from the top, highlighted, decaying to normal over 600ms |

**`prefers-reduced-motion` is mandatory.** Replace every transform-based animation with a
colour/opacity change only; keep the flash (it carries information), drop the movement.
Stop the conic sweep entirely.

---

# Part 2 — Application architecture

## 2.1 Server/client boundary

Next.js App Router. The split follows one principle: **render everything from the server
except the parts that mutate in real time.**

| Rendered on server | Rendered on client |
| --- | --- |
| Catalogue listing, filters, pagination | The live bid panel |
| Auction detail shell — images, description, seller | Price, countdown, bid feed, viewer count |
| Static chrome, nav, footer | The bid form |
| SEO metadata, Open Graph | Connection status |

The detail page is the interesting case: the server fetches the full snapshot (including the
current `seq` from `ARCHITECTURE §5`) and passes it to the client component as the initial
state. So the page is meaningful on first paint — real price, real countdown — and the socket
connects afterward to take over. No loading spinner on a page that search engines and link
previews will see.

## 2.2 Structure

```
frontend/
  app/
    layout.tsx                   fonts, ambient background, providers
    page.tsx                     landing
    auctions/
      page.tsx                   catalogue (server)
      [id]/
        page.tsx                 snapshot fetch (server)
        live-panel.tsx           'use client' — the real-time surface
    sell/page.tsx
    me/page.tsx

  components/
    auction/
      PriceDisplay.tsx           animated mono numerals
      CountdownTimer.tsx         server-time-offset aware
      BidForm.tsx                optimistic submit
      BidFeed.tsx                virtualized, animated insert
      ViewerCount.tsx            presence
      AuctionCard.tsx            catalogue tile
      StatusBadge.tsx            live / ending / ended
    ui/                          shadcn primitives, restyled to the tokens
    fx/
      AmbientGlow.tsx            fixed radial background
      GridSubstrate.tsx          masked dot grid
      GrainOverlay.tsx           SVG noise
      EdgeLitPanel.tsx           the standard card wrapper
      ConicBorder.tsx            live-only rotating border
      HudCorners.tsx

  lib/
    realtime/
      socket-manager.ts          one WebSocket for the whole app
      useAuctionSocket.ts        subscribe/unsubscribe per auction
      useAuctionStream.ts        EventSource variant (phase 2)
      event-buffer.ts            rAF coalescing — see 2.5
      seq-tracker.ts             drop stale, detect gaps, request resnapshot
    api/                         typed fetch client
    stores/
      connection-store.ts        zustand: status, retry count, server offset
    types/
      protocol.ts                mirrors the Go message envelope
```

## 2.3 State, in four layers

Being explicit about which layer owns what prevents the usual mess where the same price lives
in three places and they disagree.

1. **Server components** — catalogue data, auction metadata. Never changes client-side.
2. **TanStack Query** — anything fetched over REST. Real-time events don't trigger refetches;
   they patch the cache directly via `queryClient.setQueryData`. The cache is the single
   source of truth for auction state.
3. **Zustand** — connection status, server-time offset, retry count. Genuinely global, tiny,
   changes on a different cadence from the data.
4. **`useState`** — form inputs, open/closed, hover. Local and nothing more.

The rule that keeps it coherent: **real-time events mutate the Query cache, and components
read only from the Query cache.** No component subscribes to the socket and holds its own
copy of the price.

## 2.4 One socket for the whole app

`socket-manager.ts` is a module-level singleton holding one `WebSocket`. Components call
`useAuctionSocket(auctionId)`, which registers a subscription; the manager reference-counts
and sends `subscribe` / `unsubscribe` frames as components mount and unmount.

Why not one socket per component: the catalogue page shows twelve live auctions. Twelve
sockets would be twelve handshakes, twelve ping/pong timers, and — on HTTP/1.1 — would
collide with the browser's six-connections-per-origin limit. One multiplexed socket is both
the simpler client and the better exercise of the backend's room design.

Responsibilities: connect/reconnect with exponential backoff plus jitter (1s → 30s cap),
pause when `document.hidden` and resync on return, queue outbound messages while
disconnected, and drive the `seq` tracking in 2.6.

## 2.5 The performance problem, and the fix

A busy auction emits several events per second. Twelve cards on the catalogue page each
animating a price change means potentially 30+ React renders per second, each triggering a
glow animation. That will drop frames, and dropped frames on a "futuristic" UI look worse
than a plain one.

**Coalesce in `requestAnimationFrame`.** Incoming events go into a buffer; a single rAF
callback drains it and applies all updates in one React update per frame. Six events in one
frame become one render showing the final price.

Plus:

- **Cap visible update rate at ~10/sec per element.** Humans cannot read faster, and the
  number roll needs ~180ms to be legible. Beyond that, show the latest value and skip
  intermediate animations.
- **Animate only `transform` and `opacity`.** Never `box-shadow`, `filter`, or `width` in a
  per-event animation — they trigger paint on every frame. For the glow, pre-render the
  shadow and animate its *opacity* via a pseudo-element.
- **Virtualize the bid feed past ~50 rows.** A popular auction accumulates hundreds.
- **`content-visibility: auto`** on off-screen catalogue cards.
- **Drop the conic sweep and grain on low-end devices** — gate on `navigator.hardwareConcurrency`
  or just on viewport width as a cheap proxy.

Budget: 60fps with 12 live cards, under 16ms per frame on a mid-range laptop. Verify with the
Performance panel while the k6 load test from phase 6 drives real traffic.

## 2.6 Correctness in the UI

**Sequence tracking.** Every event carries `seq`. The client drops anything `<=` what it has
seen, and on a gap requests a fresh snapshot. Without this, a reconnect can deliver a stale
buffered event that overwrites a newer price — a bug that shows up as "the price went down",
which users notice instantly.

**Optimistic bids.** On submit, immediately show the bid as pending with the idempotency key
attached and the button in a loading state. When `bid_placed` arrives carrying that same key,
promote it to confirmed. On error, roll back and show why. If no confirmation arrives within
5 seconds, show "still confirming" rather than failing — the bid may well have succeeded and
the socket just hiccupped.

**Clock skew.** The server snapshot includes `serverTime`. Compute `offset = serverTime -
Date.now()` once at load, and render every countdown against `Date.now() + offset`. A user
whose laptop clock is four minutes fast must not see an auction end early. Re-sync the offset
on every reconnect.

**Countdown ticking.** Drive all timers from one shared `requestAnimationFrame` loop in a
context, not a `setInterval` per card. Twelve intervals drift apart from each other and the
mismatched seconds are visible.

## 2.7 Accessibility

Dark, glowing UIs fail accessibility by default, so this needs active attention:

- **Contrast**: `--color-text-secondary` on `--color-bg-surface` must clear 4.5:1. Check it;
  the muted greys in a futuristic palette are usually the first thing to fail.
- **`aria-live="polite"`** on the price, so screen readers announce changes. Outbid
  notifications are `assertive`.
- **Never colour-only**: an outbid state shows an icon and text, not just a red border.
- **Visible focus**: a 2px `--color-accent` ring with offset. On a dark theme the default
  browser outline is nearly invisible, so this must be explicit.
- **`prefers-reduced-motion`** as described in 1.5.

## 2.8 Libraries

| Need | Choice |
| --- | --- |
| Styling | Tailwind v4 (CSS-first `@theme`, native OKLCH) |
| Primitives | shadcn/ui, restyled to the tokens — own the code, don't fight a theme |
| Animation | Motion (formerly Framer Motion) for orchestration; raw CSS for per-event flashes |
| Animated numerals | `number-flow` — purpose-built digit rolling, handles tabular alignment |
| Server state | TanStack Query v5 |
| Client state | Zustand |
| Toasts | Sonner, restyled |
| Virtualization | TanStack Virtual |
| Charts (phase 7) | Recharts, or visx if you want more control |
| Icons | Lucide |

Deliberately not: a component library with its own theme system (you'd spend longer
overriding it), a CSS-in-JS runtime (unnecessary cost on a page that re-renders often),
or a WebSocket wrapper library (the native API is the thing you're trying to learn).

---

# Part 3 — Screens

**Landing.** Full-bleed ambient glow, grid substrate, large mono headline. A single live
auction card as the hero, actually connected and actually ticking — the product demoing
itself beats any screenshot.

**Catalogue.** Responsive grid of `AuctionCard`s. Each shows image, title, current price
(animated), countdown, bid count, status badge. Live cards get the cyan edge treatment;
ended cards desaturate. Filter rail on the left on desktop, sheet on mobile.

**Auction detail** — the centrepiece. Two columns on desktop:

```
┌──────────────────────────┬────────────────────────────┐
│  Image                   │  ⌐ HUD corners ¬           │
│                          │  Title, seller             │
│  Description             │                            │
│  Specs                   │  CURRENT BID               │
│                          │  ₹ 1,24,500   ← 56px mono  │
│                          │  ▲ ₹2,500 from last bid    │
│                          │                            │
│                          │  ENDS IN                   │
│                          │  00:04:17                  │
│                          │                            │
│                          │  [ bid input ] [ PLACE ]   │
│                          │  min next: ₹1,25,000       │
│                          │                            │
│                          │  ● 47 watching   ● live    │
│                          │  ⌞                      ⌟  │
│                          ├────────────────────────────┤
│                          │  BID FEED                  │
│                          │  ▸ rahul    ₹1,24,500  2s  │
│                          │  ▸ priya    ₹1,22,000  18s │
│                          │  ▸ you      ₹1,20,000  41s │
└──────────────────────────┴────────────────────────────┘
```

The right column is the only part that is a client component. It carries the conic border
while live, and it is the one place on the site where all the effects stack.

**Sell.** Multi-step form with a live preview of the card as it will appear. Datetime
pickers for start/end.

**Me.** Tabs for active bids (live, with status: winning / outbid), won, watchlist, and
auctions you're selling.

---

# Part 4 — How this maps onto the roadmap

The visual system is built incrementally alongside the backend phases, not as a big redesign
at the end.

| Phase | Frontend work |
| --- | --- |
| 0 | Fonts, `@theme` tokens, `AmbientGlow`, `GridSubstrate`, `GrainOverlay`, `EdgeLitPanel`. Build these first — everything later sits inside them. |
| 1 | Catalogue + detail, polling. Static `PriceDisplay` and `CountdownTimer`. Design looks finished; it just isn't live yet. |
| 2 | SSE wired in. `PriceDisplay` starts animating, bid feed animates inserts. **The moment it comes alive.** |
| 3 | Auth screens, protected routes, "your bid" highlighting in the feed. |
| 4 | Socket manager, optimistic bids, outbid shake, connection status, presence, reconnect UI. |
| 5 | Extension animation, final-minute amber pulse, ended state, winner reveal. |
| 6 | Performance pass: rAF coalescing, virtualization, 60fps verification, a11y audit. |
| 7 | Polish — landing page hero, price-history chart, transitions. |

Phase 2 is the payoff. Everything up to there is scaffolding for the moment two browser
windows start moving in sync.
