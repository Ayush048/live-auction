# Load test baseline

Numbers to compare against after future changes.

Run against a local instance only. Pointing these at a deployed free-tier host will
exhaust the instance and, on a metered plan, cost money.

```
# terminal 1
cd backend && PPROF_ENABLED=true PORT=8081 ./bin/api

# terminal 2
k6 run loadtest/sse-soak.js        # many idle subscribers
k6 run loadtest/ws-bid-storm.js    # bid throughput and latency
k6 run loadtest/mixed.js           # all three traffic shapes at once
```

Each script takes its sizing from environment variables — see the header of each file.

## What these are actually for

The interesting failures in this system are not slow responses but unbounded growth: a
subscription whose cleanup never runs, a room that is never deleted, a goroutine parked
forever on a channel. Every script therefore samples `/debug/pprof/goroutine` and the
server's own Prometheus counters, and the headline number in each run below is whether
goroutines returned to baseline.

There is also a Go generator at `backend/cmd/loadtest` which does the same thing without
needing k6 installed, and exits non-zero if goroutines do not come back down.

## Baseline — 18 Dec 2026

Apple Silicon laptop, Postgres 16 in Docker, API and load generator on the same machine,
single API instance.

### sse-soak.js — 300 idle subscribers, 40s

| Measure | Value |
| --- | --- |
| SSE connections held | 300, flat for the whole run |
| Control requests failed | 0% |
| **Goroutines** | **9 → 610 under load → 9 after** |

Roughly two goroutines per connection, which is what the handler plus subscription
design predicts.

### ws-bid-storm.js — 40 bidders, 35s sessions, one bid per 200ms

| Measure | Value |
| --- | --- |
| Connect success | 100% |
| Bid round trip (send → own broadcast) | avg 10ms, p95 **15ms**, p99 17ms |
| Bids accepted / rejected | 1,938 / 10,982 |
| Dropped clients | 0 |
| Messages received | 29,949 |

The rejection rate is a property of the test, not a defect. Forty bidders across six
auctions bidding every 200ms means six or seven clients hitting the same asking price at
once; the row lock serialises them and everyone but the winner is correctly told their
figure is stale. Accepted bids track the number of distinct price steps.

### mixed.js — 150 watchers, 20 bidders, 10 browsers, 40s

| Measure | Value |
| --- | --- |
| Connect success | 100% |
| Bid round trip | avg 15ms, p95 **22ms** |
| Catalogue request duration | p95 **12ms** |
| Checks passed | 800/800 |
| Dropped clients | 0 |
| **Goroutines** | **9 → 9** |

Bid latency rises from 15ms to 22ms with 150 SSE watchers also connected, which is the
cost of fanning each event out to more subscribers. Catalogue reads are unaffected.

## Notes on the k6 scripts

Three things cost real time to work out, and are worth knowing before editing them:

- **The VU function must be `async` and await the socket closing.** Returning
  synchronously ends the iteration immediately, tearing the connection down after a
  millisecond. The first run produced 45,000 two-millisecond sessions and measured
  nothing but handshakes.
- **k6 v2 has no `socket.setTimeout`/`setInterval`.** Use the standard globals. The
  older per-socket methods throw inside `onopen`, which closes every connection and
  looks exactly like the server rejecting them.
- **One account per VU.** The server caps a user at five concurrent sockets, and a VU
  starting its next iteration dials before the previous socket has unregistered.
- **A stream ending in a client timeout is success**, so those requests carry
  `responseCallback: http.expectedStatuses(0, 200)` and the failure threshold is scoped
  to control requests only.
- **Only count a connect failure if `onopen` never fired.** Sockets torn down when the
  scenario ends also raise an error, which otherwise scores a healthy run at 66%.

## What to watch for on a re-run

- **Goroutines not returning to baseline.** A leak. Capture
  `/debug/pprof/goroutine?debug=2` and look for many goroutines parked on the same
  channel receive; that stack names the leak directly.
- **`auction_dropped_clients_total` climbing.** Clients falling behind faster than they
  read. Expected under extreme load, not during a steady run.
- **`auction_bid_tx_duration_seconds` p95 rising.** Lock contention on popular auctions.
- **Broadcast latency p95 above ~10ms locally.** Something is doing work inside the hub
  goroutine that should not be there.

## Not yet measured

- A full 10-minute soak. These runs expose cleanup bugs but not slow memory growth.
- Heap profiles over time.
- More than one API instance, which needs the Redis bus from Phase 7.
