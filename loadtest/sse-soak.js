/**
 * Holds many SSE connections open at once.
 *
 * This build of k6 has no SSE module, so each VU opens the stream as a long HTTP
 * request and simply holds it. That is exactly the load an SSE subscriber puts on the
 * server — a connection, a subscription, a goroutine — which is what this is for.
 * Events delivered are counted from the server's own metrics rather than parsed here.
 *
 * Run: k6 run loadtest/sse-soak.js
 * Env: BASE, SOAK_VUS, SOAK_DURATION
 */
import http from "k6/http";
import { sleep } from "k6";
import { Trend } from "k6/metrics";

import { BASE, provision, serverMetric } from "./lib.js";

const VUS = Number(__ENV.SOAK_VUS || 300);
const DURATION = __ENV.SOAK_DURATION || "60s";

// Seconds each VU holds its stream open. Slightly under the stage so the run ends
// cleanly rather than being torn down mid-request.
const HOLD = Number(__ENV.SOAK_HOLD || 50);

const serverGoroutines = new Trend("server_goroutines");
const serverSSEConnections = new Trend("server_sse_connections");

export const options = {
  scenarios: {
    soak: {
      executor: "constant-vus",
      vus: VUS,
      duration: DURATION,
      gracefulStop: "15s",
    },
    // A single VU sampling the server while the load runs, so growth is visible
    // rather than inferred afterwards.
    observer: {
      executor: "constant-vus",
      vus: 1,
      duration: DURATION,
      exec: "observe",
      gracefulStop: "5s",
    },
  },
  thresholds: {
    // Scoped to the control requests. The streams themselves end in a deliberate
    // client-side timeout, which k6 would otherwise score as a failure.
    "http_req_failed{name:control}": ["rate<0.01"],
    // The real assertion: the server actually held the connections open.
    server_sse_connections: ["avg>0"],
  },
};

export function setup() {
  return provision({ accounts: 1, auctions: 4 });
}

export default function (data) {
  const auctionId = data.auctions[__VU % data.auctions.length];
  // The request returns when the hold expires; k6 counts that as a timeout, so the
  // timeout is the intended duration rather than a failure condition.
  http.get(`${BASE}/api/auctions/${auctionId}/stream`, {
    timeout: `${HOLD}s`,
    tags: { name: "sse-stream" },
    // A stream has no natural end, so hitting the timeout is success, not failure.
    responseCallback: http.expectedStatuses(0, 200),
  });
}

export function observe() {
  const goroutines = goroutineCount();
  if (goroutines !== null) serverGoroutines.add(goroutines);

  const connections = serverMetric("auction_sse_connections");
  if (connections !== null) serverSSEConnections.add(connections);

  sleep(5);
}

function goroutineCount() {
  const res = http.get(`${BASE}/debug/pprof/goroutine?debug=1`, { tags: { name: "control" } });
  if (res.status !== 200) return null;
  const match = /goroutine profile: total (\d+)/.exec(res.body);
  return match ? Number(match[1]) : null;
}

export function teardown() {
  const goroutines = goroutineCount();
  const dropped = serverMetric("auction_dropped_clients_total");
  const events = serverMetric("auction_sse_connections");
  console.log(`teardown: goroutines=${goroutines} sse_connections=${events} dropped_clients=${dropped}`);
}
