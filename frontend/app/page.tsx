import Link from "next/link";

import { AuctionCard } from "@/components/auction/AuctionCard";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { listAuctions } from "@/lib/api/auctions";

export const dynamic = "force-dynamic";

export default async function Home() {
  let featured;
  try {
    featured = await listAuctions({ status: "live", limit: 3 });
  } catch {
    featured = null;
  }

  return (
    <div className="mx-auto min-h-screen max-w-6xl px-6 sm:px-10">
      <header className="flex items-center gap-3 border-b border-border py-6 font-semibold">
        <span aria-hidden="true" className="brand-mark">
          ↗
        </span>
        Live Auction
      </header>

      <main className="py-16 sm:py-24">
        <section className="mx-auto max-w-2xl text-center">
          <h1 className="text-[clamp(2.5rem,7vw,4rem)] leading-[1.05] font-medium tracking-tight">
            Bid in real time.
          </h1>
          <p className="mx-auto mt-5 max-w-lg text-lg text-text-secondary">
            Prices move the moment someone bids. No refreshing, no guessing where the
            auction stands.
          </p>
          <Link
            href="/auctions"
            className="focus-ring mt-8 inline-block rounded-xl bg-accent px-7 py-3 font-medium text-bg-base"
          >
            Browse auctions
          </Link>
        </section>

        <section className="mt-20">
          <h2 className="mb-5 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">Live right now</h2>

          {featured && featured.auctions.length > 0 ? (
            <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
              {featured.auctions.map((auction) => (
                <AuctionCard key={auction.id} auction={auction} initialNow={Date.parse(featured.serverTime)} />
              ))}
            </div>
          ) : (
            <EdgeLitPanel className="px-6 py-14 text-center text-text-muted">
              {featured
                ? "No live auctions at the moment."
                : "Could not reach the auction service. Is the API running?"}
            </EdgeLitPanel>
          )}
        </section>
      </main>
    </div>
  );
}
