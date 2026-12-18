"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";

import { apiUrl } from "@/lib/api/client";
import { auctionKeys, type AuctionSnapshot } from "@/lib/api/auctions";
import { syncServerTime } from "@/lib/time/clock";
import { parseServerMessage, type ServerMessage } from "@/lib/types/protocol";

/** Event types the detail page currently handles. More arrive in Phases 4 and 5. */
const SUBSCRIBED_EVENTS = ["snapshot", "bid_placed", "extended", "ended", "started"] as const;

const RECENT_BID_LIMIT = 20;

/**
 * Streams one auction over Server-Sent Events.
 *
 * `EventSource` reconnects on its own and replays `Last-Event-ID`, so there is no
 * reconnect logic here — that is the main thing SSE buys over a raw socket.
 *
 * Messages patch the TanStack Query cache directly. Nothing here triggers a refetch,
 * and no component keeps its own copy of the auction state.
 */
export function useAuctionStream(auctionId: string, initialSeq: number, enabled = true): void {
  const queryClient = useQueryClient();

  // Refs rather than state: these drive the connection, and changing them must not
  // re-render or tear down the stream.
  const lastSeq = useRef(initialSeq);
  const sourceRef = useRef<EventSource | null>(null);

  useEffect(() => {
    if (!enabled) return;

    let closed = false;

    const apply = (message: ServerMessage) => {
      syncServerTime(message.serverTime);

      queryClient.setQueryData<AuctionSnapshot>(auctionKeys.detail(auctionId), (previous) => {
        if (!previous) return previous;

        if (message.type === "snapshot") {
          return {
            ...previous,
            auction: message.payload.auction,
            recentBids: message.payload.recentBids,
            viewers: message.payload.viewers,
            seq: message.seq,
            serverTime: message.serverTime,
          };
        }

        if (message.type === "bid_placed") {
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

        return previous;
      });
    };

    const connect = (fromSeq: number) => {
      if (closed) return;

      const url = apiUrl(`/api/auctions/${auctionId}/stream`);
      // Only needed for the very first connection. On its own reconnects the browser
      // sends Last-Event-ID, which the server prefers over this parameter.
      if (fromSeq > 0) url.searchParams.set("lastSeq", String(fromSeq));

      const source = new EventSource(url);
      sourceRef.current = source;

      const onMessage = (raw: MessageEvent<string>) => {
        const message = parseServerMessage(raw.data);
        if (!message) return;

        // Stale: already applied. Happens after a reconnect replays an overlap.
        if (message.seq <= lastSeq.current) return;

        // A gap means an event was dropped somewhere. Reconnecting without a position
        // forces a fresh snapshot, which is cheaper than guessing what was missed.
        if (message.type !== "snapshot" && message.seq > lastSeq.current + 1) {
          source.close();
          lastSeq.current = 0;
          connect(0);
          return;
        }

        lastSeq.current = message.seq;
        apply(message);
      };

      for (const name of SUBSCRIBED_EVENTS) {
        source.addEventListener(name, onMessage as EventListener);
      }
    };

    connect(lastSeq.current);

    return () => {
      closed = true;
      sourceRef.current?.close();
      sourceRef.current = null;
    };
  }, [auctionId, enabled, queryClient]);
}
