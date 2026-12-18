import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";

import { ItemImage } from "@/components/auction/ItemImage";
import { LiveBidPanel } from "@/components/auction/LiveBidPanel";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { getAuction } from "@/lib/api/auctions";
import { ApiError } from "@/lib/api/client";

export const dynamic = "force-dynamic";

/**
 * Per-listing metadata, so a shared auction link previews as the item rather than as
 * the site. Failure is not fatal: a missing auction still renders notFound below.
 */
export async function generateMetadata({ params }: { params: Promise<{ id: string }> }): Promise<Metadata> {
  const { id } = await params;
  try {
    const snapshot = await getAuction(id);
    return {
      title: snapshot.auction.title,
      description: snapshot.description || `Bidding now, listed by ${snapshot.sellerName}.`,
      openGraph: {
        // type and siteName are repeated from the layout on purpose: Next merges
        // metadata shallowly, so defining openGraph here replaces the parent's
        // entirely rather than extending it.
        type: "website",
        siteName: "Live Auction",
        title: snapshot.auction.title,
        description: snapshot.description || `Bidding now, listed by ${snapshot.sellerName}.`,
        images: snapshot.imageUrl ? [{ url: snapshot.imageUrl }] : undefined,
      },
    };
  } catch {
    return { title: "Auction" };
  }
}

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
            <ItemImage
              src={snapshot.imageUrl}
              alt={snapshot.auction.title}
              sizes="(max-width: 1024px) 100vw, 55vw"
              priority
              className="object-cover"
            />
          </EdgeLitPanel>

          <EdgeLitPanel className="p-6 sm:p-7">
            <h2 className="mb-3 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">About this lot</h2>
            <p className="leading-relaxed text-text-secondary">
              {snapshot.description || "The seller did not provide a description."}
            </p>
          </EdgeLitPanel>
        </div>

        <LiveBidPanel auctionId={id} initialData={snapshot} />
      </div>
    </div>
  );
}
