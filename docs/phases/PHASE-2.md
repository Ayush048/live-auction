# Phase 2 — Server-Sent Events

**Goal:** the price moves live. Polling is deleted. This is the first real milestone — two
browser windows should move in sync.

**Prerequisite:** Phase 1 complete.

Read `AGENTS.md` first. Rules 2, 4 and 6 are the ones this phase tests.

---

## Tasks

### 1. Event bus — `internal/realtime/bus.go`

An in-process publish/subscribe bus. Phase 7 swaps the implementation for Redis, so the
interface must not leak transport details.

```go
type Event struct {
    AuctionID string
    Seq       int64
    Type      ServerMessageType
    Payload   any
}

type Bus interface {
    Publish(ctx context.Context, e Event)
    Subscribe(auctionID string) (<-chan Event, func())  // returns unsubscribe
}
```

- Implementation holds `map[string]map[chan Event]struct{}` guarded by a `sync.RWMutex`.
- Subscriber channels are **buffered** (capacity 32).
- **`Publish` must never block** (rule 4). If a subscriber's channel is full, drop the event
  for that subscriber and increment a `dropped` counter. Use `select { case ch <- e: default: }`.
- `Subscribe` returns a cleanup func that removes the channel and closes it exactly once.

### 2. SSE broker — `internal/realtime/sse.go`

Two endpoints:

- `GET /api/auctions/:id/stream` — one auction, with snapshot and replay. Used by the
  detail page.
- `GET /api/stream/auctions?ids=a,b,c` — live deltas for many auctions over **one**
  connection, no snapshot. Used by the catalogue.

The second exists because a connection per card would hit the browser's
six-connections-per-origin limit on HTTP/1.1, and the catalogue shows a dozen cards.
`Bus.Subscribe` therefore takes a variadic list of auction ids and returns a single
channel.

- Headers: `Content-Type: text/event-stream`, `Cache-Control: no-cache`,
  `Connection: keep-alive`, `X-Accel-Buffering: no`.
- Obtain `http.Flusher` via type assertion; `500` if unavailable.
- On connect:
  1. Read `Last-Event-ID` header, falling back to a `?lastSeq=` query param.
  2. If absent or 0 → send a full `snapshot` event.
  3. If present → replay `auction_events` where `seq > lastSeq`, capped at 100 events; if
     there are more than 100, send a fresh `snapshot` instead.
- Then `Subscribe` to the bus and forward events.
- Wire format, exactly:
  ```
  id: <seq>\n
  event: <type>\n
  data: <json of ServerMessage>\n
  \n
  ```
  **Flush after every event** (rule: SSE without flushing silently buffers and the client
  sees nothing).
- Heartbeat every 15s: write `: ping\n\n` and flush. Keeps proxies from timing out.
- Exit the loop on `r.Context().Done()`, and always call the unsubscribe func
  (`defer`). A leaked subscription is a leaked goroutine.

### 3. Publish after commit

In the bid HTTP handler (not in `bid.Service`):

```go
result, err := bidService.PlaceBid(ctx, params)
if err != nil { /* map and return */ }
// transaction has committed; only now do we publish
if !result.Replayed {   // a replay wrote nothing, so there is nothing to announce
    bus.Publish(ctx, realtime.Event{...bid_placed...})
}
```

No separate `extended` event this phase. It would need its own `seq`, allocated inside
the bid transaction, and reusing the bid's `seq` breaks the client's "discard anything
at or below the last seq I applied" rule. `bid_placed` already carries the new `endsAt`,
so nothing is lost. Phase 5 allocates the second sequence number and adds the event.

**This ordering is rule 2 and is non-negotiable.** Publishing inside the transaction means a
rollback leaves every browser showing a bid that does not exist.

### 4. Replay query

`GetEventsSince(ctx, auctionID, sinceSeq, limit)` → ordered by `seq` ascending. Used by both
the SSE reconnect path and, in Phase 4, the WebSocket subscribe path.

### 5. Frontend — `lib/realtime/useAuctionStream.ts`

```ts
function useAuctionStream(auctionId: string, enabled: boolean): void
```

- Opens an `EventSource` to `${API_URL}/api/auctions/${auctionId}/stream`.
- Parses frames with `parseServerMessage` from `lib/types/protocol.ts`. Ignores nulls.
- **Sequence tracking** (rule 6): keep `lastSeq` in a ref. Drop any message with
  `seq <= lastSeq`. On a gap (`seq > lastSeq + 1`), close and reopen without `lastSeq` to
  force a fresh snapshot.
- Applies every message by **patching the TanStack Query cache** with `setQueryData`
  (rule 9). It must never call `invalidateQueries` or trigger a refetch.
- Maintains the server-time offset from `serverTime` on each message.
- Closes the `EventSource` on unmount. Verify there is no leak by checking the Network tab
  after navigating away.

### 6. Frontend — animation

Now that data moves, `PriceDisplay` comes alive:

- Replace the static number with `number-flow` for digit rolling. Keep `tabular-nums`.
- On increase: cyan flash on the containing panel, decaying over 600ms. Implement as an
  **opacity transition on a pre-rendered glow pseudo-element** — do not animate `box-shadow`
  (rule 13).
- `BidFeed`: new rows slide in from the top (transform only) and the highlight decays over
  600ms.
- `prefers-reduced-motion`: keep the colour flash, drop all movement (rule 14).
- `aria-live="polite"` on the price.

### 7. Delete the polling

Remove `refetchInterval` from the Phase 1 queries. Deliberate and visible — this is the
moment the architecture pays off.

---

## Acceptance criteria

1. Two browser windows on the same auction: a bid in one appears in the other in under
   200ms, with no refetch visible in the Network tab.
2. The catalogue page shows live prices on all cards simultaneously.
3. Killing the backend mid-stream causes `EventSource` to reconnect automatically, and on
   reconnect the client's state matches the database exactly.
4. Reconnecting with a stale `lastSeq` replays only the missed events — confirm by placing
   3 bids while disconnected and seeing exactly 3 arrive.
5. Reconnecting after 150+ missed events delivers a fresh `snapshot`, not a replay.
6. **No goroutine leak**: with `/debug/pprof/goroutine` enabled, open 20 SSE connections,
   close them all, and confirm the goroutine count returns to its baseline within 30s.
7. A slow consumer does not stall others: a subscriber whose channel is full is dropped and
   the `dropped` counter increments; all other clients keep receiving events.
8. The heartbeat keeps an idle connection open for 5+ minutes without disconnecting.
9. With `prefers-reduced-motion: reduce`, nothing translates or scales; the flash remains.
10. `go build ./... && go vet ./... && go test -race ./...` clean.
11. `pnpm build && pnpm lint` clean.

---

## Do not

- Do not add WebSocket yet — Phase 4. SSE is one-way, and bids still go over REST this phase.
- Do not add authentication — Phase 3.
- Do not keep polling as a "fallback". Delete it.
- Do not publish events inside the bid transaction.
- Do not block in `Publish`.
- Do not hold auction state in component `useState`. The Query cache is the source of truth.

---

## Notes

Two failures are near-certain if you are not careful, so check for them explicitly:

**Missing flush.** Without `flusher.Flush()` after each write, Go buffers the response and
the browser receives nothing for a long time. The symptom looks like a dead connection.

**Leaked subscriptions.** If the unsubscribe func is not deferred, every disconnected client
leaves a goroutine and a channel behind. Under any real traffic the process grows until it
is killed. Criterion 6 exists specifically to catch this, so run it rather than reasoning
about it.
