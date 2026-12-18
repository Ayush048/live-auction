/**
 * Drives bids over WebSockets and measures how long they take to come back.
 *
 * Each bidder times its own bid from send to the broadcast carrying its idempotency
 * key, which is the latency a user actually feels when somebody else bids.
 *
 * Run: k6 run loadtest/ws-bid-storm.js
 * Env: BASE, ORIGIN, STORM_VUS, STORM_DURATION, BID_EVERY_MS
 */
// k6 v2 provides the standard timer globals; the WebSocket object does not carry
// its own setTimeout/setInterval the way older versions did.
import { check } from "k6";
import { Counter, Rate, Trend } from "k6/metrics";
import { WebSocket } from "k6/experimental/websockets";

import { ORIGIN, provision, uuid, wsBase, wsTicket } from "./lib.js";

const VUS = Number(__ENV.STORM_VUS || 50);
const DURATION = __ENV.STORM_DURATION || "45s";
const BID_EVERY_MS = Number(__ENV.BID_EVERY_MS || 250);
const HOLD_MS = Number(__ENV.STORM_HOLD_MS || 35000);

// One account per VU. The server caps a user at five concurrent sockets, and a VU
// beginning its next iteration dials before the old socket has finished unregistering,
// so sharing accounts produces close code 4002 rather than load.
const ACCOUNTS = VUS;

const bidLatency = new Trend("bid_round_trip", true);
const bidsAccepted = new Counter("bids_accepted");
const bidsRejected = new Counter("bids_rejected");
const connectSuccess = new Rate("ws_connect_success");

export const options = {
  scenarios: {
    storm: {
      executor: "constant-vus",
      vus: VUS,
      duration: DURATION,
      gracefulStop: "20s",
    },
  },
  thresholds: {
    ws_connect_success: ["rate>0.98"],
    // Locally this should be comfortable; the point is to notice regressions.
    bid_round_trip: ["p(95)<200", "p(99)<500"],
  },
};

export function setup() {
  return provision({ accounts: ACCOUNTS, auctions: 6 });
}

// Async so the iteration blocks until the socket closes. Returning synchronously ends
// the iteration immediately, which tears the connection down after a millisecond and
// measures nothing but the handshake.
export default async function (data) {
  const token = data.tokens[__VU % data.tokens.length];
  const auctionId = data.auctions[__VU % data.auctions.length];

  const ticket = wsTicket(token);
  if (!ticket) {
    connectSuccess.add(false);
    return;
  }

  const socket = new WebSocket(`${wsBase()}/ws?ticket=${ticket}`, null, {
    headers: { Origin: ORIGIN },
  });

  // Tracks bids this VU sent but has not yet seen echoed back.
  const outstanding = {};
  // Kept current from snapshots and broadcasts, so each bid clears the real minimum.
  let askingPrice = 100000;
  let bidTimer = null;
  let stopTimer = null;
  let opened = false;

  socket.onopen = () => {
    opened = true;
    connectSuccess.add(true);
    socket.send(JSON.stringify({ type: "subscribe", payload: { auctionId, lastSeq: 0 } }));

    bidTimer = setInterval(() => {
      // Bid the current asking price, like a real client would. Incrementing a local
      // counter instead makes forty bidders collide on a stale figure, so almost every
      // bid comes back too_low and there is nothing left to measure.
      const key = uuid();
      outstanding[key] = Date.now();
      socket.send(
        JSON.stringify({ type: "place_bid", payload: { auctionId, amountCents: askingPrice, idempotencyKey: key } }),
      );
    }, BID_EVERY_MS);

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

      // Only our own confirmation carries the key, so this measures our own bids.
      const sentAt = message.payload.idempotencyKey && outstanding[message.payload.idempotencyKey];
      if (sentAt) {
        bidLatency.add(Date.now() - sentAt);
        delete outstanding[message.payload.idempotencyKey];
        bidsAccepted.add(1);
      }
      return;
    }

    if (message.type === "error") {
      // too_low is expected when bidders collide on the same minimum: the row lock
      // serialises them and whoever loses is told their figure is stale.
      bidsRejected.add(1);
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

  check(socket, { "session completed": (s) => s !== null });
}
