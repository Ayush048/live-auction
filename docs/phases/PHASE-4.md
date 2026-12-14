# Phase 4 — WebSocket

**Goal:** bidirectional real-time. Bids go over the socket, outbid notifications are
targeted, presence works, and reconnection is provably correct.

**Prerequisite:** Phase 3 complete.

This is the hardest phase and the reason the backend is written in Go. Rules 4, 5, 6 and 10
all apply. Read `AGENTS.md` and `docs/ARCHITECTURE.md` §5 and §7 before starting.

---

## Tasks

### 1. WebSocket ticket — `POST /ws/ticket`

The browser `WebSocket` constructor cannot set headers, so a bearer token cannot be sent on
the upgrade. Use a ticket (`docs/ARCHITECTURE.md` §7):

- `RequireAuth`-protected. Returns `{"ticket": "<random 32 bytes, base64url>"}`.
- Stored in memory: `map[string]ticketEntry{userID, expiresAt}`, TTL **30 seconds**,
  **single use** — deleted on redemption.
- Background sweeper evicting expired entries every 30s.

### 2. Upgrade handler — `GET /ws?ticket=...`

- `github.com/coder/websocket`, `websocket.Accept`.
- **Validate the `Origin` header against the configured allow-list before accepting**
  (rule 5). Reject with `403` on mismatch. Do not set `InsecureSkipVerify`, and do not
  accept a missing `Origin` in production. This is Cross-Site WebSocket Hijacking and it is
  a real vulnerability, not a formality.
- Redeem the ticket → user id. Invalid or expired → close with code `4001`.
- Enforce a max of 5 concurrent connections per user; reject beyond that with `4002`.
- `conn.SetReadLimit(32 * 1024)`.

### 3. Hub — `internal/realtime/hub.go`

The central pattern of the project. **One goroutine owns all mutable state**, so no mutex is
needed on the rooms map.

```go
type Hub struct {
    register   chan *Client
    unregister chan *Client
    broadcast  chan Event
    targeted   chan targetedEvent   // to one user
    rooms      map[string]map[*Client]struct{}  // auctionID -> clients
    byUser     map[string]map[*Client]struct{}  // userID    -> clients
}

func (h *Hub) Run(ctx context.Context)   // select loop; the ONLY writer of rooms/byUser
```

- `Run` selects over the channels and returns on `ctx.Done()`, closing all clients.
- Subscribe/unsubscribe are messages to the hub, never direct map writes from a client
  goroutine.
- When a room becomes empty, delete the key so the map does not grow without bound.
- Broadcast emits a `presence` event when a room's size changes.

### 4. Client — `internal/realtime/client.go`

```go
type Client struct {
    conn   *websocket.Conn
    userID string
    send   chan []byte        // buffered, capacity 64
    subs   map[string]int64   // auctionID -> lastSeq delivered
}
```

**`readPump`** (one goroutine per client):
- Read loop with a context deadline; decode via `DecodeClientMessage`.
- `subscribe` → ask the hub to join the room, then send a snapshot or a replay (see 5).
- `unsubscribe` → leave the room.
- `place_bid` → call `bid.Service.PlaceBid`, then publish **after** it returns (rule 2).
- `ping` → reply `pong`.
- Malformed message → send an `error` with `code: "invalid_message"`; do not close the
  connection for a single bad frame.
- On exit: unregister from the hub exactly once.

**`writePump`** (one goroutine per client):
- Drain `send` and write each frame with a 10s write timeout.
- `time.Ticker` every 30s sending a ping; close the connection if a pong does not arrive
  within 10s.
- On `send` being closed, write a close frame and return.

**The slow-consumer drop (rule 4) — the most important detail in the phase:**

```go
select {
case c.send <- data:
default:
    // Client cannot keep up. Drop it rather than blocking the hub.
    close(c.send)
    hub.unregister <- c
    metrics.DroppedClients.Inc()
}
```

Never `c.send <- data` without the `default`. Blocking here stalls the hub goroutine and
freezes every other user on the site.

### 5. Subscribe with replay

On `subscribe{auctionId, lastSeq}`:

- `lastSeq == 0` → full `snapshot`.
- `lastSeq > 0` and the gap is <= 100 events → replay from `auction_events` in `seq` order.
- Gap > 100 → full `snapshot` instead. Replaying thousands of events is slower than
  re-reading the row.
- Record the delivered `seq` in `client.subs` so the client's position is known.

### 6. Targeted outbid events

When a bid displaces a previous winner, send `outbid` **only to that user's connections**
via `hub.targeted`, not to the room. Other bidders must not learn who was outbid.

### 7. Frontend — `lib/realtime/socket-manager.ts`

A module-level singleton (rule 10). Components never construct a `WebSocket`.

- `connect()` — fetches a ticket, opens the socket, authenticates.
- **Reference-counted subscriptions**: `subscribe(auctionId, handler)` returns an
  unsubscribe func. Sends a `subscribe` frame on the first subscriber for an auction, and
  `unsubscribe` when the count reaches zero.
- **Reconnect with exponential backoff and jitter**: 1s, 2s, 4s… capped at 30s, each delay
  multiplied by `0.5 + Math.random() * 0.5`. Without jitter, a backend restart makes every
  client reconnect in lockstep and knock it over again.
- Resubscribes to all active auctions on reconnect, each with its current `lastSeq`.
- Queues outbound messages while disconnected, flushing on reconnect, with a cap of 20.
- Pauses on `document.hidden` after 60s, resyncs on `visibilitychange`.
- Maintains the server-time offset.

### 8. Frontend — hooks and UI

- `useAuctionSocket(auctionId)` — subscribes via the manager, patches the Query cache
  (rule 9), tracks `seq` and discards stale or out-of-order messages (rule 6).
- **Optimistic bids**: on submit, insert a pending bid with its `idempotencyKey` and
  disable the button. Confirm when `bid_placed` arrives carrying that key. Roll back on
  `error`. After 5 seconds with no confirmation, show "still confirming" rather than
  failing — the bid may have succeeded.
- `ConnectionStatus` component: a dot — cyan connected, amber reconnecting, red offline.
  While disconnected, desaturate the live panel to 60% and disable the bid form.
- Outbid: 2px horizontal shake over 120ms (transform only, rule 13), border flashes
  `--color-down`, plus a Sonner toast.
- `ViewerCount` from `presence` events.
- Honour `prefers-reduced-motion` — drop the shake, keep the colour change.
- Migrate bidding from REST to the socket. **Keep `POST /api/auctions/:id/bids` working** as
  a fallback and for tests.

---

## Acceptance criteria

1. Three tabs bidding against each other stay perfectly consistent; no tab shows a stale or
   lower price at rest.
2. Pulling the network for 20 seconds, then restoring it: the client reconnects and catches
   up to exactly the correct state, with no duplicated or missing bids in the feed.
3. The outbid user sees the notification; the other tabs do not.
4. Viewer count rises and falls as tabs open and close, reaching 0 when all close.
5. One socket per tab regardless of how many auction cards are rendered. Verify in the
   Network tab on the catalogue page.
6. **Slow consumer**: throttle one tab to 2G in devtools and flood bids. That tab is dropped
   and reconnects; **every other tab keeps updating smoothly**. Then confirm the counter
   incremented. This is the criterion that proves rule 4.
7. A connection with a bad or missing `Origin` is rejected with 403.
8. An expired (>30s) or reused ticket is rejected with close code `4001`.
9. A 6th concurrent connection for one user is rejected with `4002`.
10. Optimistic bids confirm on `bid_placed` and roll back on `error`.
11. Backend restart: all clients reconnect with jittered backoff, not simultaneously.
    Confirm the reconnects are spread out in the server log.
12. **No goroutine leak**: open and close 50 connections; the goroutine count returns to
    baseline within 30s.
13. `go test -race ./...` clean, including a hub test that registers/unregisters 100
    clients concurrently.
14. `pnpm build && pnpm lint` clean.

---

## Do not

- Do not write to `rooms` or `byUser` from anywhere except the hub's `Run` goroutine.
- Do not send on `client.send` without a `default` case.
- Do not use `InsecureSkipVerify` or skip `Origin` validation, even in dev — configure
  `localhost` in the allow-list instead.
- Do not put the access token in the WebSocket URL. Use the ticket.
- Do not open a socket per component or per auction.
- Do not add a WebSocket wrapper library.
- Do not implement the auction closer — Phase 5.

---

## Notes

**Do the experiment in criterion 6 deliberately.** Remove the `default` case, throttle one
tab, and watch every other browser freeze. Then put it back. It takes five minutes and it is
the clearest demonstration of backpressure you will get.

A subtle ordering bug to watch for: if `place_bid` publishes the broadcast before
`PlaceBid` returns, or inside the transaction, clients can receive a bid that later rolls
back. Publish strictly after the call returns successfully.
