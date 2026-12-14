"use client";

import NumberFlow from "@number-flow/react";

type Size = "sm" | "md" | "lg";

const sizes: Record<Size, string> = {
  sm: "text-xl",
  md: "text-3xl",
  lg: "text-[clamp(2.25rem,6vw,3.5rem)] leading-none",
};

type Props = {
  valueCents: number;
  size?: Size;
  label?: string;
  className?: string;
};

const format = { style: "currency", currency: "INR", maximumFractionDigits: 0 } as const;

/**
 * Renders a money value, rolling the digits when it changes.
 *
 * The flash is keyed on the value so the animation restarts on every change without any
 * state to keep in sync. It animates opacity on a pseudo-element rather than the shadow
 * itself, because animating `box-shadow` repaints on every frame.
 *
 * Tabular figures are not decorative: without them a price ticking from 1,199 to 1,200
 * shifts the whole row sideways.
 */
export function PriceDisplay({ valueCents, size = "md", label, className = "" }: Props) {
  return (
    <div className={className}>
      {label ? (
        <h3 className="mb-2 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">{label}</h3>
      ) : null}
      <p className={`relative font-mono font-medium tabular-nums ${sizes[size]}`} aria-live="polite">
        <span key={valueCents} className="price-flash" aria-hidden="true" />
        <NumberFlow value={Math.round(valueCents / 100)} format={format} locales="en-IN" />
      </p>
    </div>
  );
}
