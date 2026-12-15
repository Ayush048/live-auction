"use client";

import { useQuery } from "@tanstack/react-query";

import { AuctionCard } from "@/components/auction/AuctionCard";
import { auctionKeys, listAuctions, type ListAuctionsResponse } from "@/lib/api/auctions";
import { useAuctionsRealtime } from "@/lib/realtime/useAuctionRealtime";
import { syncServerTime } from "@/lib/time/clock";

type Props = {
  initialData: ListAuctionsResponse;
  status?: string;
};

/**
 * The catalogue grid.
 *
 * Server-rendered for the first paint, then kept current by a single SSE connection
 * covering every live card. The query below is never refetched on a timer.
 */
export function AuctionGrid({ initialData, status }: Props) {
  const { data } = useQuery({
    queryKey: auctionKeys.list(status),
    queryFn: () => listAuctions({ status, limit: 24 }),
    initialData,
  });

  // Only live auctions can change, so only they are worth streaming.
  useAuctionsRealtime(
    data.auctions.filter((auction) => auction.status === "live").map((auction) => auction.id),
    status,
  );

  syncServerTime(data.serverTime);
  const initialNow = Date.parse(data.serverTime);

  if (data.auctions.length === 0) {
    return (
      <p className="rounded-2xl border border-border px-6 py-16 text-center text-text-muted">
        Nothing here yet. Try a different filter.
      </p>
    );
  }

  return (
    <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
      {data.auctions.map((auction) => (
        <AuctionCard key={auction.id} auction={auction} initialNow={initialNow} />
      ))}
    </div>
  );
}
