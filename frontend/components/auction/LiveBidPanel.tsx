"use client";

import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";

import { BidFeed } from "@/components/auction/BidFeed";
import { BidForm } from "@/components/auction/BidForm";
import { ConnectionStatus } from "@/components/auction/ConnectionStatus";
import { CountdownTimer } from "@/components/auction/CountdownTimer";
import { PriceDisplay } from "@/components/auction/PriceDisplay";
import { StatusBadge } from "@/components/auction/StatusBadge";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { HudCorners } from "@/components/fx/HudCorners";
import { auctionKeys, getAuction, type AuctionSnapshot } from "@/lib/api/auctions";
import { useAuth } from "@/lib/auth/store";
import { formatCents } from "@/lib/format";
import { useAuctionRealtime } from "@/lib/realtime/useAuctionRealtime";
import { useConnectionStatus } from "@/lib/realtime/useAuctionRealtime";
import { syncServerTime } from "@/lib/time/clock";
import type { OutbidPayload } from "@/lib/types/protocol";

type Props = {
  auctionId: string;
  initialData: AuctionSnapshot;
};

export function LiveBidPanel({ auctionId, initialData }: Props) {
  const { data } = useQuery({
    queryKey: auctionKeys.detail(auctionId),
    queryFn: () => getAuction(auctionId),
    initialData,
  });

  const authenticated = useAuth((state) => state.status === "authenticated");
  const userId = useAuth((state) => state.user?.id);
  const connection = useConnectionStatus();
  const [outbid, setOutbid] = useState<OutbidPayload | null>(null);
  const [shake, setShake] = useState(0);
  const [extended, setExtended] = useState(0);
  const dismissTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Detects the end time moving, which is anti-sniping having fired. Derived during
  // render rather than synced in an effect.
  const [seenEndsAt, setSeenEndsAt] = useState(data.auction.endsAt);
  if (seenEndsAt !== data.auction.endsAt) {
    setSeenEndsAt(data.auction.endsAt);
    if (Date.parse(data.auction.endsAt) > Date.parse(seenEndsAt)) {
      setExtended((count) => count + 1);
    }
  }

  const live = data.auction.status === "live";
  const closed = data.auction.status.startsWith("ended") || data.auction.status === "cancelled";
  // The server rejects this anyway; saying so up front beats letting someone type an
  // amount and then bounce off a 403.
  const isSeller = userId !== undefined && userId === data.sellerId;

  const handleOutbid = useCallback((payload: OutbidPayload) => {
    setOutbid(payload);
    // Bumping a counter restarts the CSS animation without any state to reset.
    setShake((count) => count + 1);
  }, []);

  useAuctionRealtime({ auctionId, initialSeq: initialData.seq, enabled: live, onOutbid: handleOutbid });

  useEffect(() => {
    if (!outbid) return;
    dismissTimer.current = setTimeout(() => setOutbid(null), 8_000);
    return () => {
      if (dismissTimer.current) clearTimeout(dismissTimer.current);
    };
  }, [outbid]);

  syncServerTime(data.serverTime);
  const initialNow = Date.parse(data.serverTime);
  const { auction, recentBids, viewers } = data;

  // A dropped connection means the price on screen may be stale, so the panel is
  // visibly de-emphasised rather than quietly lying.
  const stale = authenticated && live && (connection === "reconnecting" || connection === "offline");

  return (
    <div className="space-y-5">
      <EdgeLitPanel
        glow={live ? "strong" : "none"}
        className={`relative p-6 transition-opacity duration-300 sm:p-7 ${stale ? "opacity-60" : ""}`}
      >
        {live ? <HudCorners /> : null}

        <div className="mb-6 flex items-start justify-between gap-4">
          <div className="min-w-0">
            <h1 className="truncate text-xl font-medium">{auction.title}</h1>
            <p className="mt-1 truncate text-sm text-text-muted">Listed by {data.sellerName}</p>
          </div>
          <StatusBadge status={auction.status} />
        </div>

        {/* Keys are prefixed because these two are siblings and both counters start
            at 0; bumping the counter restarts the animation without extra state. */}
        <div key={`shake-${shake}`} className={shake > 0 ? "outbid-shake" : undefined}>
          <PriceDisplay
            valueCents={auction.currentPriceCents}
            size="lg"
            label={auction.bidCount === 0 ? "Starting price" : "Current bid"}
          />
        </div>

        <div key={`extended-${extended}`} className={extended > 0 ? "extended-pop" : undefined}>
          <CountdownTimer
            endsAt={auction.endsAt}
            initialNow={initialNow}
            label={closed ? "Closed" : "Ends in"}
            size="lg"
            className="mt-6"
          />
        </div>

        {extended > 0 && live ? (
          <p role="status" className="mt-3 text-sm text-warn">
            Auction extended — someone bid in the final seconds.
          </p>
        ) : null}

        {closed ? (
          <div className="mt-6 rounded-xl border border-border bg-bg-raised px-4 py-4">
            {auction.status === "ended_sold" && auction.currentWinnerName ? (
              <>
                <p className="text-xs tracking-[0.08em] text-text-muted uppercase">Winner</p>
                <p className="mt-1 text-lg font-medium text-accent">{auction.currentWinnerName}</p>
                <p className="mt-1 font-mono text-sm tabular-nums text-text-secondary">
                  {formatCents(auction.currentPriceCents)}
                </p>
              </>
            ) : (
              <>
                <p className="font-medium">Not sold</p>
                <p className="mt-1 text-sm text-text-muted">
                  {auction.bidCount === 0
                    ? "This auction ended without any bids."
                    : "Bidding did not reach the seller's reserve price."}
                </p>
              </>
            )}
          </div>
        ) : null}

        {outbid ? (
          <p
            role="status"
            className="mt-5 flex items-start gap-2 rounded-xl border border-down/40 bg-bg-raised px-4 py-3 text-sm text-down"
          >
            <span aria-hidden="true">▲</span>
            <span>
              You were outbid. Your {formatCents(outbid.yourBidCents)} was beaten by{" "}
              {formatCents(outbid.currentPriceCents)}.
            </span>
          </p>
        ) : null}

        <div className="mt-7">
          <BidForm
            auctionId={auctionId}
            minNextBidCents={auction.minNextBidCents}
            incrementCents={auction.minIncrementCents}
            disabled={!live || isSeller}
            disabledReason={
              isSeller && live
                ? "This is your listing. Sellers cannot bid on their own auctions."
                : closed
                ? auction.status === "ended_sold" && auction.currentWinnerName
                  ? `Won by ${auction.currentWinnerName} at ${formatCents(auction.currentPriceCents)}.`
                  : "This auction closed without a winner."
                : "This auction has not started yet."
            }
          />
        </div>

        <dl className="mt-7 grid grid-cols-3 gap-4 border-t border-border pt-5 text-sm">
          <div>
            <dt className="text-text-muted">Bids</dt>
            <dd className="font-mono tabular-nums">{auction.bidCount}</dd>
          </div>
          <div>
            <dt className="text-text-muted">Increment</dt>
            <dd className="font-mono tabular-nums">{formatCents(auction.minIncrementCents)}</dd>
          </div>
          <div>
            <dt className="text-text-muted">Watching</dt>
            <dd className="font-mono tabular-nums">{viewers > 0 ? viewers : "—"}</dd>
          </div>
        </dl>

        <div className="mt-4 flex justify-end">
          <ConnectionStatus enabled={authenticated && live} />
        </div>
      </EdgeLitPanel>

      <EdgeLitPanel className="overflow-hidden">
        <h2 className="px-5 pt-5 pb-3 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">Bid feed</h2>
        <BidFeed bids={recentBids} initialNow={initialNow} />
      </EdgeLitPanel>
    </div>
  );
}
