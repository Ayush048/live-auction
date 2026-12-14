import Image from "next/image";
import Link from "next/link";
import { notFound } from "next/navigation";

import { LiveBidPanel } from "@/components/auction/LiveBidPanel";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { getAuction } from "@/lib/api/auctions";
import { ApiError } from "@/lib/api/client";

export const dynamic = "force-dynamic";

/**
 * The snapshot is fetched on the server so the page is meaningful on first paint —
 * real price, real countdown, no spinner — and so link previews and crawlers see it.
 * Only the right-hand column is a client component.
 */
export default async function AuctionDetailPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;

  let snapshot;
  try {
    snapshot = await getAuction(id);
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) notFound();
    throw error;
  }

  return (
    <div className="mx-auto max-w-6xl px-6 py-10 sm:px-10">
      <Link href="/auctions" className="focus-ring mb-6 inline-block text-sm text-text-muted hover:text-text-secondary">
        ← All auctions
      </Link>

      <div className="grid gap-6 lg:grid-cols-[1.15fr_1fr]">
        <div className="space-y-6">
          <EdgeLitPanel className="relative aspect-[4/3] overflow-hidden">
            {snapshot.imageUrl ? (
              <Image
                src={snapshot.imageUrl}
                alt={snapshot.auction.title}
                fill
                sizes="(max-width: 1024px) 100vw, 55vw"
                priority
                className="object-cover"
              />
            ) : null}
          </EdgeLitPanel>

          <EdgeLitPanel className="p-6 sm:p-7">
            <h2 className="mb-3 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">About this lot</h2>
            <p className="leading-relaxed text-text-secondary">
              {snapshot.description || "No description provided."}
            </p>
          </EdgeLitPanel>
        </div>

        <LiveBidPanel auctionId={id} initialData={snapshot} />
      </div>
    </div>
  );
}
