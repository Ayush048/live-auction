import type { AuctionStatus } from "@/lib/types/protocol";

const labels: Record<AuctionStatus, string> = {
  draft: "Draft",
  scheduled: "Scheduled",
  live: "Live",
  ended_sold: "Sold",
  ended_unsold: "Unsold",
  cancelled: "Cancelled",
};

/**
 * Status is never conveyed by colour alone — the label carries the meaning and the
 * colour reinforces it.
 */
export function StatusBadge({ status }: { status: AuctionStatus }) {
  const live = status === "live";
  const tone = live
    ? "border-accent-dim text-accent"
    : status === "scheduled"
      ? "border-border-bright text-text-secondary"
      : "border-border text-text-muted";

  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium tracking-[0.06em] uppercase ${tone}`}
    >
      {live ? <span aria-hidden="true" className="size-1.5 rounded-full bg-accent live-pulse" /> : null}
      {labels[status]}
    </span>
  );
}
