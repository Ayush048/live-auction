"use client";

import { useVirtualizer } from "@tanstack/react-virtual";
import { useRef } from "react";

import { useAuth } from "@/lib/auth/store";
import { formatCents, relativeTime } from "@/lib/format";
import { useServerNow } from "@/lib/time/clock";
import type { BidSummary } from "@/lib/types/protocol";

/** Past this many rows the list is virtualized rather than fully rendered. */
const VIRTUALIZE_ABOVE = 50;

const ROW_HEIGHT = 44;
const VIEWPORT_HEIGHT = 420;

type RowProps = {
  bid: BidSummary;
  leading: boolean;
  mine: boolean;
  now: number;
};

function Row({ bid, leading, mine, now }: RowProps) {
  return (
    <>
      <span className={leading ? "font-medium text-accent" : "text-text-secondary"}>
        {bid.bidderName}
        {mine ? (
          <span className="ml-2 rounded border border-border px-1.5 py-0.5 text-[10px] tracking-wide text-text-muted uppercase">
            You
          </span>
        ) : null}
      </span>
      <span className="flex items-center gap-4">
        <span className="font-mono tabular-nums">{formatCents(bid.amountCents)}</span>
        <span className="w-8 text-right font-mono text-xs tabular-nums text-text-muted">
          {relativeTime(bid.createdAt, now)}
        </span>
      </span>
    </>
  );
}

type ListProps = {
  bids: BidSummary[];
  myName?: string;
  now: number;
};

/**
 * Virtualized list for long histories.
 *
 * Kept in its own component because the virtualizer returns functions, which makes the
 * React Compiler skip memoization for whatever component calls it. Isolating it here
 * means only this list opts out rather than the whole feed.
 */
function VirtualBidList({ bids, myName, now }: ListProps) {
  const scrollRef = useRef<HTMLDivElement>(null);

  const virtualizer = useVirtualizer({
    count: bids.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 8,
  });

  return (
    <div ref={scrollRef} style={{ height: VIEWPORT_HEIGHT }} className="overflow-auto">
      <ol style={{ height: virtualizer.getTotalSize(), position: "relative" }}>
        {virtualizer.getVirtualItems().map((item) => {
          const bid = bids[item.index];
          return (
            <li
              key={bid.id}
              className="absolute inset-x-0 flex items-center justify-between gap-4 border-b border-border px-5 text-sm"
              style={{ height: item.size, transform: `translateY(${item.start}px)` }}
            >
              <Row bid={bid} leading={item.index === 0} mine={bid.bidderName === myName} now={now} />
            </li>
          );
        })}
      </ol>
    </div>
  );
}

function SimpleBidList({ bids, myName, now }: ListProps) {
  return (
    <ol className="divide-y divide-border">
      {bids.map((bid, index) => (
        // Keyed by bid id, so only genuinely new rows mount and animate.
        <li key={bid.id} className="bid-row flex items-center justify-between gap-4 px-5 py-3 text-sm">
          <Row bid={bid} leading={index === 0} mine={bid.bidderName === myName} now={now} />
        </li>
      ))}
    </ol>
  );
}

type Props = {
  bids: BidSummary[];
  initialNow: number;
};

export function BidFeed({ bids, initialNow }: Props) {
  const now = useServerNow(initialNow);
  // Matched on display name because bids expose no bidder id — deliberately, so the
  // public feed cannot be used to enumerate users. Phase 4 delivers a targeted event
  // to the bidder over the WebSocket, which is the authoritative signal.
  const myName = useAuth((state) => state.user?.displayName);

  if (bids.length === 0) {
    return <p className="px-5 py-6 text-sm text-text-muted">No bids yet. Be the first.</p>;
  }

  // A popular auction accumulates hundreds of bids; rendering them all makes every
  // subsequent update walk the whole list.
  if (bids.length > VIRTUALIZE_ABOVE) {
    return <VirtualBidList bids={bids} myName={myName} now={now} />;
  }

  return <SimpleBidList bids={bids} myName={myName} now={now} />;
}
