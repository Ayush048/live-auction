import Link from "next/link";

import { AuctionGrid } from "@/components/auction/AuctionGrid";
import { listAuctions } from "@/lib/api/auctions";

export const metadata = { title: "Auctions", description: "Live lots, updating as people bid." };

export const dynamic = "force-dynamic";

const filters = [
  { label: "All", value: undefined },
  { label: "Live", value: "live" },
  { label: "Upcoming", value: "scheduled" },
  { label: "Sold", value: "ended_sold" },
] as const;

export default async function AuctionsPage({
  searchParams,
}: {
  searchParams: Promise<{ status?: string }>;
}) {
  const { status } = await searchParams;

  let initialData = null;
  try {
    initialData = await listAuctions({ status, limit: 24 });
  } catch {
    // Rendered as an unreachable state below rather than an error page.
  }

  return (
    <div className="mx-auto max-w-6xl px-6 py-10 sm:px-10">
      <header className="mb-8">
        <h1 className="text-3xl font-medium tracking-tight">Auctions</h1>
        <p className="mt-2 text-text-muted">Live lots, updating as people bid.</p>
      </header>

      <nav className="mb-8 flex gap-2" aria-label="Filter auctions by status">
        {filters.map((filter) => {
          const active = status === filter.value;
          return (
            <Link
              key={filter.label}
              href={filter.value ? `/auctions?status=${filter.value}` : "/auctions"}
              aria-current={active ? "page" : undefined}
              className={`focus-ring rounded-full border px-4 py-1.5 text-sm transition-colors ${
                active
                  ? "border-accent-dim bg-bg-raised text-accent"
                  : "border-border text-text-secondary hover:border-border-bright"
              }`}
            >
              {filter.label}
            </Link>
          );
        })}
      </nav>

      {initialData ? (
        <AuctionGrid initialData={initialData} status={status} />
      ) : (
        <p className="rounded-2xl border border-border px-6 py-16 text-center text-text-muted">
          Could not reach the auction service. Is the API running?
        </p>
      )}
    </div>
  );
}
