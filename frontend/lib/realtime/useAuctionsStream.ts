"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";

import { apiUrl } from "@/lib/api/client";
import { applyToList } from "@/lib/realtime/apply";
import { EventBuffer } from "@/lib/realtime/event-buffer";
import { parseServerMessage } from "@/lib/types/protocol";

/** Lifecycle events that can change a catalogue card. */
const SUBSCRIBED_EVENTS = ["bid_placed", "extended", "ended", "started"] as const;

/**
 * Streams live updates for a whole page of auctions over one connection.
 *
 * One EventSource per card would mean a dozen connections, which on HTTP/1.1 collides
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

    // One cache update per animation frame rather than one per event.
    const buffer = new EventBuffer((batch) => {
      for (const message of batch) applyToList(queryClient, status, message);
    });

    const onMessage = (raw: MessageEvent<string>) => {
      const message = parseServerMessage(raw.data);
      if (!message) return;
      buffer.push(message);
    };

    for (const name of SUBSCRIBED_EVENTS) {
      source.addEventListener(name, onMessage as EventListener);
    }

    return () => {
      source.close();
      buffer.dispose();
    };
  }, [key, status, queryClient]);
}
