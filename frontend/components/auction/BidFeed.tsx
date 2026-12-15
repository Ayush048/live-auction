"use client";

import { useAuth } from "@/lib/auth/store";
import { formatCents, relativeTime } from "@/lib/format";
import { useServerNow } from "@/lib/time/clock";
import type { BidSummary } from "@/lib/types/protocol";

type Props = {
  bids: BidSummary[];
  initialNow: number;
};

/**
 * Bid history, newest first.
 *
 * Phase 2 animates new rows sliding in; Phase 6 virtualizes this once a popular auction
 * accumulates hundreds of rows.
 */
export function BidFeed({ bids, initialNow }: Props) {
  const now = useServerNow(initialNow);
  // Matched on display name because bids expose no bidder id — deliberately, so the
  // public feed cannot be used to enumerate users. Phase 4 delivers a targeted event
  // to the bidder over the WebSocket, which replaces this.
  const myName = useAuth((state) => state.user?.displayName);

  if (bids.length === 0) {
    return <p className="px-5 py-6 text-sm text-text-muted">No bids yet. Be the first.</p>;
  }

  return (
    <ol className="divide-y divide-border">
      {bids.map((bid, index) => (
        // Keyed by bid id, so only genuinely new rows mount and animate.
        <li key={bid.id} className="bid-row flex items-center justify-between gap-4 px-5 py-3 text-sm">
          <span className={index === 0 ? "font-medium text-accent" : "text-text-secondary"}>
            {bid.bidderName}
            {myName && bid.bidderName === myName ? (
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
        </li>
      ))}
    </ol>
  );
}
