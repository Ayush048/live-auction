"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";

import { useAuth } from "@/lib/auth/store";
import { applyToDetail, applyToList } from "@/lib/realtime/apply";
import { EventBuffer } from "@/lib/realtime/event-buffer";
import { socketManager, type ConnectionStatus } from "@/lib/realtime/socket-manager";
import { useAuctionStream } from "@/lib/realtime/useAuctionStream";
import { useAuctionsStream } from "@/lib/realtime/useAuctionsStream";
import type { OutbidPayload } from "@/lib/types/protocol";

/**
 * Keeps a page of auctions live.
 *
 * Signed-in users share the single application socket across every card; anonymous
 * visitors use the multiplexed SSE stream. Either way it is one connection for the
 * whole grid, not one per card.
 */
export function useAuctionsRealtime(auctionIds: string[], status?: string): void {
  const queryClient = useQueryClient();
  const authStatus = useAuth((state) => state.status);
  const authenticated = authStatus === "authenticated";

  useAuctionsStream(authenticated ? [] : auctionIds, status);

  // Sorted and joined so a re-render with the same set does not resubscribe.
  const key = [...auctionIds].sort().join(",");

  useEffect(() => {
    if (!authenticated || key === "") return;

    socketManager.start();

    // A dozen live cards can each emit several events a second. Coalescing them into
    // one update per frame keeps the grid at 60fps under load.
    const buffer = new EventBuffer((batch) => {
      for (const message of batch) applyToList(queryClient, status, message);
    });

    const unsubscribes = key
      .split(",")
      .map((auctionId) => socketManager.subscribe(auctionId, 0, (message) => buffer.push(message)));

    return () => {
      for (const unsubscribe of unsubscribes) unsubscribe();
      buffer.dispose();
    };
  }, [key, authenticated, status, queryClient]);
}

/** Subscribes to connection status for display. */
export function useConnectionStatus(): ConnectionStatus {
  const [status, setStatus] = useState<ConnectionStatus>(() => socketManager.getStatus());
  useEffect(() => socketManager.onStatus(setStatus), []);
  return status;
}

interface Options {
  auctionId: string;
  initialSeq: number;
  enabled: boolean;
  onOutbid?: (payload: OutbidPayload) => void;
}

/**
 * Keeps an auction live, choosing the transport by who is watching.
 *
 * Signed-in users get the WebSocket: it is bidirectional, so bids go up it and
 * targeted outbid notices come back down. Anonymous visitors get SSE, which needs no
 * credential and reconnects on its own — and they are the majority of traffic.
 */
export function useAuctionRealtime({ auctionId, initialSeq, enabled, onOutbid }: Options): void {
  const queryClient = useQueryClient();
  const status = useAuth((state) => state.status);
  const authenticated = status === "authenticated";

  // Anonymous visitors fall back to the read-only stream.
  useAuctionStream(auctionId, initialSeq, enabled && status === "anonymous");

  useEffect(() => {
    if (!enabled || !authenticated) return;

    socketManager.start();
    return socketManager.subscribe(auctionId, initialSeq, (message) => {
      if (message.type === "outbid") {
        onOutbid?.(message.payload);
        return;
      }
      applyToDetail(queryClient, auctionId, message);
    });
    // initialSeq is the starting position only; changing it must not resubscribe.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [auctionId, enabled, authenticated, queryClient, onOutbid]);
}
