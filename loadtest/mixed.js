/**
 * The realistic shape of traffic: a lot of people watching, a few bidding, and some
 * browsing the catalogue — all at once.
 *
 * Running the three together is what catches interference between them, such as the
 * hub goroutine being slowed by work that should not be on it.
 *
 * Run: k6 run loadtest/mixed.js
 */
import http from "k6/http";
import { check, sleep } from "k6";
import { Counter, Rate, Trend } from "k6/metrics";
import { WebSocket } from "k6/experimental/websockets";

import { BASE, ORIGIN, provision, uuid, wsBase, wsTicket } from "./lib.js";

const WATCHERS = Number(__ENV.MIXED_WATCHERS || 150);
const BIDDERS = Number(__ENV.MIXED_BIDDERS || 20);
const BROWSERS = Number(__ENV.MIXED_BROWSERS || 10);
const DURATION = __ENV.MIXED_DURATION || "45s";
const HOLD_MS = Number(__ENV.MIXED_HOLD_MS || 35000);

const bidLatency = new Trend("bid_round_trip", true);
const bidsAccepted = new Counter("bids_accepted");
const connectSuccess = new Rate("ws_connect_success");

export const options = {
  scenarios: {
    watchers: {
      executor: "constant-vus",
      vus: WATCHERS,
      duration: DURATION,
      exec: "watch",
      gracefulStop: "15s",
    },
    bidders: {
      executor: "constant-vus",
      vus: BIDDERS,
      duration: DURATION,
      exec: "bid",
      gracefulStop: "20s",
    },
    browsers: {
      executor: "constant-vus",
      vus: BROWSERS,
      duration: DURATION,
      exec: "browse",
      gracefulStop: "5s",
    },
  },
  thresholds: {
    "http_req_failed{name:control}": ["rate<0.01"],
    "http_req_failed{name:catalogue}": ["rate<0.01"],
    "http_req_duration{name:catalogue}": ["p(95)<500"],
    bid_round_trip: ["p(95)<250"],
    ws_connect_success: ["rate>0.95"],
  },
};

export function setup() {
  // One account per VU. Sharing accounts trips the five-sockets-per-user cap, because
  // a VU starting its next iteration dials before the previous socket has finished
  // unregistering.
  return provision({ accounts: BIDDERS, auctions: 8 });
}

/** Anonymous viewer on the SSE stream, which is the bulk of real traffic. */
export function watch(data) {
  const auctionId = data.auctions[__VU % data.auctions.length];
  http.get(`${BASE}/api/auctions/${auctionId}/stream`, {
    timeout: "30s",
    tags: { name: "sse-stream" },
    responseCallback: http.expectedStatuses(0, 200),
  });
}

/** Signed-in bidder on the WebSocket. */
export async function bid(data) {
  const token = data.tokens[__VU % data.tokens.length];
  const auctionId = data.auctions[__VU % data.auctions.length];

  const ticket = wsTicket(token);
  if (!ticket) {
    connectSuccess.add(false);
    return;
  }

  const socket = new WebSocket(`${wsBase()}/ws?ticket=${ticket}`, null, { headers: { Origin: ORIGIN } });
  const outstanding = {};
  let askingPrice = 100000;
  let bidTimer = null;
  let stopTimer = null;
  let opened = false;

  socket.onopen = () => {
    opened = true;
    connectSuccess.add(true);
    socket.send(JSON.stringify({ type: "subscribe", payload: { auctionId, lastSeq: 0 } }));

    bidTimer = setInterval(() => {
      const key = uuid();
      outstanding[key] = Date.now();
      socket.send(
        JSON.stringify({ type: "place_bid", payload: { auctionId, amountCents: askingPrice, idempotencyKey: key } }),
      );
    }, 400);

    stopTimer = setTimeout(() => socket.close(), HOLD_MS);
  };

  socket.onmessage = (event) => {
    const message = JSON.parse(event.data);
    if (message.type === "snapshot") {
      askingPrice = message.payload.auction.minNextBidCents;
      return;
    }
    if (message.type === "bid_placed") {
      askingPrice = Math.max(askingPrice, message.payload.minNextBidCents);
      const sentAt = message.payload.idempotencyKey && outstanding[message.payload.idempotencyKey];
      if (sentAt) {
        bidLatency.add(Date.now() - sentAt);
        delete outstanding[message.payload.idempotencyKey];
        bidsAccepted.add(1);
      }
    }
  };

  await new Promise((resolve) => {
    socket.onerror = () => {
      // Only a failure to establish counts. A socket torn down when the scenario ends
      // also raises an error, and scoring that as a connect failure makes a healthy
      // run look broken.
      if (!opened) connectSuccess.add(false);
      resolve();
    };
    socket.onclose = () => {
      if (bidTimer) clearInterval(bidTimer);
      if (stopTimer) clearTimeout(stopTimer);
      resolve();
    };
  });
}

/** Someone clicking around the catalogue while all that is going on. */
export function browse(data) {
  const list = http.get(`${BASE}/api/auctions?status=live&limit=12`, { tags: { name: "catalogue" } });
  check(list, { "catalogue ok": (r) => r.status === 200 });

  const auctionId = data.auctions[Math.floor(Math.random() * data.auctions.length)];
  const detail = http.get(`${BASE}/api/auctions/${auctionId}`, { tags: { name: "catalogue" } });
  check(detail, { "detail ok": (r) => r.status === 200 });

  sleep(1);
}
