import type { QueryClient } from "@tanstack/react-query";

import { auctionKeys, type AuctionSnapshot, type ListAuctionsResponse } from "@/lib/api/auctions";
import { syncServerTime } from "@/lib/time/clock";
import type { ServerMessage } from "@/lib/types/protocol";

const RECENT_BID_LIMIT = 20;

/**
 * Applies a server message to the query cache.
 *
 * Shared by the SSE and WebSocket transports so both produce identical state. Events
 * patch the cache directly and never trigger a refetch.
 */
export function applyToDetail(client: QueryClient, auctionId: string, message: ServerMessage): void {
  syncServerTime(message.serverTime);

  client.setQueryData<AuctionSnapshot>(auctionKeys.detail(auctionId), (previous) => {
    if (!previous) return previous;

    switch (message.type) {
      case "snapshot":
        return {
          ...previous,
          auction: message.payload.auction,
          recentBids: message.payload.recentBids,
          viewers: message.payload.viewers,
          seq: message.seq,
          serverTime: message.serverTime,
        };

      case "bid_placed": {
        const bid = message.payload;
        return {
          ...previous,
          auction: {
            ...previous.auction,
            currentPriceCents: bid.amountCents,
            minNextBidCents: bid.minNextBidCents,
            bidCount: bid.bidCount,
            currentWinnerName: bid.bidderName,
            // Anti-sniping may have moved this in the same transaction.
            endsAt: bid.endsAt,
          },
          recentBids: [
            { id: bid.bidId, bidderName: bid.bidderName, amountCents: bid.amountCents, createdAt: bid.createdAt },
            ...previous.recentBids.filter((existing) => existing.id !== bid.bidId),
          ].slice(0, RECENT_BID_LIMIT),
          seq: message.seq,
          serverTime: message.serverTime,
        };
      }

      case "extended":
        // Anti-sniping pushed the end time out. Only the clock moves.
        return {
          ...previous,
          auction: { ...previous.auction, endsAt: message.payload.endsAt },
          seq: message.seq,
          serverTime: message.serverTime,
        };

      case "ended":
        return {
          ...previous,
          auction: {
            ...previous.auction,
            status: message.payload.status,
            currentPriceCents: message.payload.finalPriceCents,
            currentWinnerName: message.payload.winnerName,
          },
          seq: message.seq,
          serverTime: message.serverTime,
        };

      case "started":
        return {
          ...previous,
          auction: message.payload,
          seq: message.seq,
          serverTime: message.serverTime,
        };

      case "presence":
        return { ...previous, viewers: message.payload.viewers };

      default:
        return previous;
    }
  });
}

/** Applies a live price change to a catalogue page already in the cache. */
export function applyToList(
  client: QueryClient,
  status: string | undefined,
  message: ServerMessage,
): void {
  if (message.type !== "bid_placed" && message.type !== "ended" && message.type !== "extended") return;
  syncServerTime(message.serverTime);

  client.setQueryData<ListAuctionsResponse>(auctionKeys.list(status), (previous) => {
    if (!previous) return previous;
    return {
      ...previous,
      serverTime: message.serverTime,
      auctions: previous.auctions.map((auction) => {
        if (auction.id !== message.auctionId) return auction;

        switch (message.type) {
          case "bid_placed":
            return {
              ...auction,
              currentPriceCents: message.payload.amountCents,
              minNextBidCents: message.payload.minNextBidCents,
              bidCount: message.payload.bidCount,
              currentWinnerName: message.payload.bidderName,
              endsAt: message.payload.endsAt,
            };
          case "extended":
            return { ...auction, endsAt: message.payload.endsAt };
          case "ended":
            return {
              ...auction,
              status: message.payload.status,
              currentPriceCents: message.payload.finalPriceCents,
              currentWinnerName: message.payload.winnerName,
            };
          default:
            return auction;
        }
      }),
    };
  });
}
