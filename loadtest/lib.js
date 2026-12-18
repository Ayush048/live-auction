import http from "k6/http";
import { fail } from "k6";

export const BASE = __ENV.BASE || "http://localhost:8081";
export const ORIGIN = __ENV.ORIGIN || "http://localhost:3000";

export function wsBase() {
  return BASE.replace(/^http/, "ws");
}

function uuid() {
  return "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx".replace(/[xy]/g, (c) => {
    const r = (Math.random() * 16) | 0;
    return (c === "x" ? r : (r & 0x3) | 0x8).toString(16);
  });
}

export function register(name) {
  const res = http.post(
    `${BASE}/api/auth/register`,
    JSON.stringify({ email: `k6-${uuid()}@test.local`, password: "a-good-password", displayName: name }),
    { headers: { "Content-Type": "application/json" } },
  );
  if (res.status !== 201) fail(`register failed: ${res.status} ${res.body}`);
  return JSON.parse(res.body).accessToken;
}

export function createAuction(token) {
  const now = Date.now();
  const res = http.post(
    `${BASE}/api/auctions`,
    JSON.stringify({
      title: `k6 ${uuid().slice(0, 8)}`,
      description: "load test",
      startPriceCents: 100000,
      minIncrementCents: 1000,
      startsAt: new Date(now - 3600_000).toISOString(),
      // Far enough out that anti-sniping never fires during a run.
      endsAt: new Date(now + 6 * 3600_000).toISOString(),
    }),
    { headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` } },
  );
  if (res.status !== 201) fail(`create auction failed: ${res.status} ${res.body}`);
  return JSON.parse(res.body).auction.id;
}

/**
 * Tickets are single use and expire in 30 seconds, so every connection fetches its own
 * immediately before dialling.
 */
export function wsTicket(token) {
  const res = http.post(`${BASE}/ws/ticket`, null, { headers: { Authorization: `Bearer ${token}` } });
  if (res.status !== 200) return null;
  return JSON.parse(res.body).ticket;
}

export { uuid };

/**
 * Builds the accounts and auctions a scenario needs.
 *
 * One account per five connections, because the server caps a user at five concurrent
 * sockets — sharing a token across more VUs than that produces close code 4002 rather
 * than load.
 */
export function provision({ accounts, auctions }) {
  const seller = register("k6-seller");
  const auctionIds = [];
  for (let i = 0; i < auctions; i++) auctionIds.push(createAuction(seller));

  const tokens = [];
  for (let i = 0; i < accounts; i++) tokens.push(register(`k6-user-${i}`));

  return { seller, auctions: auctionIds, tokens };
}

/** Reads a counter out of the server's Prometheus output. */
export function serverMetric(name) {
  const res = http.get(`${BASE}/metrics`, { tags: { name: "control" } });
  if (res.status !== 200) return null;
  const line = res.body.split("\n").find((l) => l.startsWith(name) && !l.startsWith("#"));
  if (!line) return null;
  return Number(line.split(" ").pop());
}
