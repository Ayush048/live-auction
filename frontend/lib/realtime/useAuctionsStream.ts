"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";

import { apiUrl } from "@/lib/api/client";
import { auctionKeys, type ListAuctionsResponse } from "@/lib/api/auctions";
import { syncServerTime } from "@/lib/time/clock";
import { parseServerMessage } from "@/lib/types/protocol";

/**
 * Streams live prices for a whole page of auctions over one connection.
 *
 * One `EventSource` per card would mean a dozen connections, which on HTTP/1.1 collides
 * with the browser's six-per-origin limit — the catalogue would simply stop updating
 * past the sixth card. The server multiplexes them instead.
 *
 * There is no snapshot on this stream: the page was server-rendered with current state,
 * and only deltas are needed from there.
 */
export function useAuctionsStream(auctionIds: string[], status?: string): void {
  const queryClient = useQueryClient();

  // Sorted and joined so that a re-render with the same set does not reconnect.
  const key = [...auctionIds].sort().join(",");

  useEffect(() => {
    if (key === "") return;

    const url = apiUrl("/api/stream/auctions");
    url.searchParams.set("ids", key);
    const source = new EventSource(url);

    const onBidPlaced = (raw: MessageEvent<string>) => {
      const message = parseServerMessage(raw.data);
      if (!message || message.type !== "bid_placed") return;

      syncServerTime(message.serverTime);
      const bid = message.payload;

      queryClient.setQueryData<ListAuctionsResponse>(auctionKeys.list(status), (previous) => {
        if (!previous) return previous;
        return {
          ...previous,
          serverTime: message.serverTime,
          auctions: previous.auctions.map((auction) =>
            auction.id === message.auctionId
              ? {
                  ...auction,
                  currentPriceCents: bid.amountCents,
                  minNextBidCents: bid.minNextBidCents,
                  bidCount: bid.bidCount,
                  currentWinnerName: bid.bidderName,
                  endsAt: bid.endsAt,
                }
              : auction,
          ),
        };
      });
    };

    source.addEventListener("bid_placed", onBidPlaced as EventListener);

    return () => source.close();
  }, [key, status, queryClient]);
}
