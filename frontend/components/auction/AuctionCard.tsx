import Image from "next/image";
import Link from "next/link";

import { CountdownTimer } from "@/components/auction/CountdownTimer";
import { PriceDisplay } from "@/components/auction/PriceDisplay";
import { StatusBadge } from "@/components/auction/StatusBadge";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import type { AuctionSummary } from "@/lib/api/auctions";

type Props = {
  auction: AuctionSummary;
  initialNow: number;
};

export function AuctionCard({ auction, initialNow }: Props) {
  const ended = auction.status.startsWith("ended") || auction.status === "cancelled";

  return (
    // content-visibility lets the browser skip layout and paint for cards scrolled out
    // of view. contain-intrinsic-size keeps the scrollbar from jumping as it does.
    <Link
      href={`/auctions/${auction.id}`}
      className="group focus-ring rounded-2xl [content-visibility:auto] [contain-intrinsic-size:auto_420px]"
    >
      <EdgeLitPanel
        glow={auction.status === "live" ? "subtle" : "none"}
        className={`h-full overflow-hidden transition-transform duration-200 group-hover:-translate-y-0.5 ${
          ended ? "opacity-70" : ""
        }`}
      >
        <div className="relative aspect-[4/3] overflow-hidden bg-bg-raised">
          {auction.imageUrl ? (
            <Image
              src={auction.imageUrl}
              alt=""
              fill
              sizes="(max-width: 768px) 100vw, 33vw"
              className={`object-cover transition-transform duration-500 group-hover:scale-[1.03] ${
                ended ? "saturate-50" : ""
              }`}
            />
          ) : null}
          <div className="absolute top-3 left-3">
            <StatusBadge status={auction.status} />
          </div>
        </div>

        <div className="p-5">
          <h2 className="mb-1 truncate font-medium">{auction.title}</h2>
          <p className="mb-4 truncate text-sm text-text-muted">{auction.sellerName}</p>

          <div className="flex items-end justify-between gap-4">
            <PriceDisplay valueCents={auction.currentPriceCents} size="sm" />
            <CountdownTimer endsAt={auction.endsAt} initialNow={initialNow} className="text-right" />
          </div>

          <p className="mt-4 border-t border-border pt-3 text-xs text-text-muted">
            {auction.bidCount === 0 ? "No bids yet" : `${auction.bidCount} bid${auction.bidCount === 1 ? "" : "s"}`}
          </p>
        </div>
      </EdgeLitPanel>
    </Link>
  );
}
