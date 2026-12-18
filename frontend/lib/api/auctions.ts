import { apiFetch } from "@/lib/api/client";
import type { AuctionState, BidSummary, SnapshotPayload } from "@/lib/types/protocol";

/** A catalogue entry: shared auction state plus the fields only REST returns. */
export interface AuctionSummary extends AuctionState {
  imageUrl?: string;
  sellerName: string;
}

export interface ListAuctionsResponse {
  auctions: AuctionSummary[];
  /** Null on the last page. */
  nextCursor: string | null;
  serverTime: string;
}

/** The full state of one auction. Phase 2 pushes the same shape over SSE. */
export interface AuctionSnapshot extends SnapshotPayload {
  imageUrl?: string;
  description: string;
  sellerName: string;
  /** Compared against the signed-in user; display names are not unique. */
  sellerId: string;
  seq: number;
  serverTime: string;
}

export interface BidListResponse {
  bids: BidSummary[];
  serverTime: string;
}

export interface PlaceBidResponse {
  bid: BidSummary;
  auction: AuctionState;
  seq: number;
  extended: boolean;
  /** True when the Idempotency-Key matched an earlier bid and nothing was written. */
  replayed: boolean;
  serverTime: string;
}

export const auctionKeys = {
  list: (status?: string) => ["auctions", "list", status ?? "all"] as const,
  detail: (id: string) => ["auctions", "detail", id] as const,
};

export function listAuctions(params: { status?: string; limit?: number; cursor?: string } = {}) {
  const query = new URLSearchParams();
  if (params.status) query.set("status", params.status);
  if (params.limit) query.set("limit", String(params.limit));
  if (params.cursor) query.set("cursor", params.cursor);
  const suffix = query.size > 0 ? `?${query}` : "";
  return apiFetch<ListAuctionsResponse>(`/api/auctions${suffix}`, { cache: "no-store" });
}

export function getAuction(id: string) {
  return apiFetch<AuctionSnapshot>(`/api/auctions/${id}`, { cache: "no-store" });
}

export interface CreateAuctionInput {
  title: string;
  description: string;
  imageUrl?: string;
  startPriceCents: number;
  minIncrementCents: number;
  reservePriceCents?: number;
  /** RFC3339. */
  startsAt: string;
  endsAt: string;
}

export function createAuction(input: CreateAuctionInput) {
  return apiFetch<AuctionSnapshot>("/api/auctions", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
}

export function placeBid(auctionId: string, amountCents: number, idempotencyKey: string) {
  return apiFetch<PlaceBidResponse>(`/api/auctions/${auctionId}/bids`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      // Makes a retry after a network blip safe: the server returns the original bid
      // instead of placing a second one.
      "Idempotency-Key": idempotencyKey,
    },
    body: JSON.stringify({ amountCents }),
  });
}
