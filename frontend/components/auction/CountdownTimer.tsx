"use client";

import { formatRemaining } from "@/lib/format";
import { useServerNow } from "@/lib/time/clock";

type Props = {
  /** RFC3339. Mutable: anti-sniping moves it. */
  endsAt: string;
  /** Server time at render, so SSR and the first client render agree. */
  initialNow: number;
  label?: string;
  size?: "sm" | "lg";
  className?: string;
};

/**
 * Counts down to `endsAt` against server time.
 *
 * Inside the final minute the timer turns amber and pulses once a second — and it is the
 * only thing on the page animating at that point, which is what makes it read as urgent
 * rather than busy.
 */
export function CountdownTimer({ endsAt, initialNow, label, size = "sm", className = "" }: Props) {
  const now = useServerNow(initialNow);
  const remaining = Date.parse(endsAt) - now;

  const ended = remaining <= 0;
  const urgent = !ended && remaining < 60_000;

  const tone = ended ? "text-text-muted" : urgent ? "text-warn" : "text-text-primary";
  const scale = size === "lg" ? "text-3xl" : "text-base";

  return (
    <div className={className}>
      {label ? (
        <h3 className="mb-2 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">{label}</h3>
      ) : null}
      <p
        className={`font-mono tabular-nums ${scale} ${tone} ${urgent ? "countdown-urgent" : ""}`}
        aria-label={ended ? "Auction ended" : `Time remaining ${formatRemaining(remaining)}`}
      >
        {ended ? "Ended" : formatRemaining(remaining)}
      </p>
    </div>
  );
}
