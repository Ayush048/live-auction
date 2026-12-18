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
 * Text colour per status. Muted is deliberately not used here: these badges sit on top
 * of a photograph, and against a light image muted text measures about 3.6:1 even over
 * the chip below, which is under the 4.5 threshold.
 */
const tones: Record<AuctionStatus, string> = {
  live: "text-accent border-accent-dim",
  scheduled: "text-text-secondary border-border-bright",
  ended_sold: "text-up border-up/40",
  ended_unsold: "text-text-secondary border-border-bright",
  cancelled: "text-text-secondary border-border-bright",
  draft: "text-text-secondary border-border-bright",
};

/**
 * Status is never conveyed by colour alone — the label carries the meaning and the
 * colour reinforces it.
 *
 * The opaque chip matters: without it the label sits directly on the item photo, and a
 * pale image leaves the text somewhere between 1.9:1 and 3.6:1 depending on status.
 * The backdrop blur keeps a busy photo from showing through as texture behind small
 * uppercase type.
 */
export function StatusBadge({ status }: { status: AuctionStatus }) {
  const live = status === "live";

  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-full border bg-bg-base/90 px-2.5 py-1 text-[11px] font-medium tracking-[0.06em] uppercase backdrop-blur-sm ${tones[status]}`}
    >
      {live ? <span aria-hidden="true" className="size-1.5 rounded-full bg-accent live-pulse" /> : null}
      {labels[status]}
    </span>
  );
}
