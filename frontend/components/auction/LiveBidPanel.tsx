"use client";

import { useQuery } from "@tanstack/react-query";

import { BidFeed } from "@/components/auction/BidFeed";
import { BidForm } from "@/components/auction/BidForm";
import { CountdownTimer } from "@/components/auction/CountdownTimer";
import { PriceDisplay } from "@/components/auction/PriceDisplay";
import { StatusBadge } from "@/components/auction/StatusBadge";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { HudCorners } from "@/components/fx/HudCorners";
import { auctionKeys, getAuction, type AuctionSnapshot } from "@/lib/api/auctions";
import { formatCents } from "@/lib/format";
import { useAuctionStream } from "@/lib/realtime/useAuctionStream";
import { syncServerTime } from "@/lib/time/clock";

type Props = {
  auctionId: string;
  initialData: AuctionSnapshot;
};

/**
 * The only client component on the auction page, and the only part that changes.
 *
 * Phase 4 moves bidding onto the WebSocket and adds presence and connection status; the
 * surrounding page stays server-rendered throughout.
 */
export function LiveBidPanel({ auctionId, initialData }: Props) {
  const { data } = useQuery({
    queryKey: auctionKeys.detail(auctionId),
    queryFn: () => getAuction(auctionId),
    initialData,
  });

  // Replaces the polling that Phase 1 used. Events patch the cache above directly.
  useAuctionStream(auctionId, initialData.seq, data.auction.status === "live");

  syncServerTime(data.serverTime);
  const initialNow = Date.parse(data.serverTime);
  const { auction, recentBids } = data;

  const live = auction.status === "live";
  const closed = auction.status.startsWith("ended") || auction.status === "cancelled";

  return (
    <div className="space-y-5">
      <EdgeLitPanel glow={live ? "strong" : "none"} className="relative p-6 sm:p-7">
        {live ? <HudCorners /> : null}

        <div className="mb-6 flex items-start justify-between gap-4">
          <div className="min-w-0">
            <h1 className="truncate text-xl font-medium">{auction.title}</h1>
            <p className="mt-1 truncate text-sm text-text-muted">Listed by {data.sellerName}</p>
          </div>
          <StatusBadge status={auction.status} />
        </div>

        <PriceDisplay
          valueCents={auction.currentPriceCents}
          size="lg"
          label={auction.bidCount === 0 ? "Starting price" : "Current bid"}
        />

        <CountdownTimer
          endsAt={auction.endsAt}
          initialNow={initialNow}
          label={closed ? "Closed" : "Ends in"}
          size="lg"
          className="mt-6"
        />

        <div className="mt-7">
          <BidForm
            auctionId={auctionId}
            minNextBidCents={auction.minNextBidCents}
            incrementCents={auction.minIncrementCents}
            disabled={!live}
            disabledReason={
              closed
                ? auction.currentWinnerName
                  ? `Won by ${auction.currentWinnerName} at ${formatCents(auction.currentPriceCents)}.`
                  : "This auction closed without a winner."
                : "This auction has not started yet."
            }
          />
        </div>

        <dl className="mt-7 grid grid-cols-2 gap-4 border-t border-border pt-5 text-sm">
          <div>
            <dt className="text-text-muted">Bids</dt>
            <dd className="font-mono tabular-nums">{auction.bidCount}</dd>
          </div>
          <div>
            <dt className="text-text-muted">Increment</dt>
            <dd className="font-mono tabular-nums">{formatCents(auction.minIncrementCents)}</dd>
          </div>
        </dl>
      </EdgeLitPanel>

      <EdgeLitPanel className="overflow-hidden">
        <h2 className="px-5 pt-5 pb-3 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">Bid feed</h2>
        <BidFeed bids={recentBids} initialNow={initialNow} />
      </EdgeLitPanel>
    </div>
  );
}
