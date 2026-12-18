# Load test baseline

Numbers to compare against after future changes. Re-run with:

```
# terminal 1
PPROF_ENABLED=true PORT=8081 ./backend/bin/api

# terminal 2
cd backend && go run ./cmd/loadtest \
  -base http://localhost:8081 -sse 400 -ws 60 -bidders 8 \
  -auctions 6 -duration 60s -bid-every 120ms
```

Run it against a local instance only. Pointing it at a deployed free-tier host will
exhaust the instance and, on a metered plan, cost money.

## Why a Go load generator rather than k6

The failures worth catching here are not slow responses — they are unbounded growth: a
subscription whose cleanup never runs, a room that is never deleted, a goroutine parked
forever on a channel. The generator therefore samples `/debug/pprof/goroutine` before,
during and after the run and fails the process if the count does not come back down.
That check is the point; the throughput numbers are secondary.

## Baseline — 18 Dec 2026

Apple Silicon laptop, Postgres 16 in Docker, API and load generator on the same machine.
Single API instance.

| Setting | Value |
| --- | --- |
| SSE subscribers | 400 |
| WebSocket subscribers | 60 |
| Bidding clients | 8 (one bid per 120ms each) |
| Auctions | 6 |
| Duration | 60s |

### Results

| Measure | Value |
| --- | --- |
| Events delivered | 229,176 (194,672 SSE + 34,504 WebSocket) |
| Bids sent | 3,864 |
| Bids rejected | 0 (2,914 accepted, 950 `too_low` from racing bidders) |
| Dropped clients | 0 |
| Dropped events | 0 |
| Round-trip bid to event | avg 13ms, worst 30ms |
| Server-side broadcast latency (SSE) | p50 ≈ 0.6ms, p95 ≈ 2.5ms, max < 25ms |
| **Goroutines** | **baseline 9 → 946 under load → 10 after (delta +1)** |

The goroutine line is the one that matters. 946 while serving 468 connections is roughly
two per connection, which is what the read/write pump design predicts. Returning to 10
afterwards means every subscription, room and pump was cleaned up.

The 950 `too_low` rejections are expected, not a fault: eight bidders racing on six
auctions will frequently collide on the same minimum, and the row lock serialises them
so the loser is told their bid is stale.

## What to watch for on a re-run

- **Goroutines not returning to baseline.** A leak. Capture
  `/debug/pprof/goroutine?debug=2` at the end and look for many goroutines parked on the
  same channel receive; that stack names the leak directly.
- **`auction_dropped_clients_total` climbing.** Clients are falling behind faster than
  they can read. Expected under extreme load, not during a steady 60s run.
- **`auction_bid_tx_duration_seconds` p95 rising.** Lock contention on popular auctions.
- **Broadcast latency p95 above ~10ms locally.** Something is doing work inside the hub
  goroutine that should not be.

## Not yet measured

- A full 10-minute soak. The 60s run is enough to expose cleanup bugs but not slow
  memory growth.
- Heap profiles over time.
- Behaviour with more than one API instance, which needs the Redis bus from Phase 7.
