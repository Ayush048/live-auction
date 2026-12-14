import type { ReactNode } from "react";

type Props = {
  children: ReactNode;
  className?: string;
  glow?: "none" | "subtle" | "strong";
};

export function EdgeLitPanel({ children, className = "", glow = "none" }: Props) {
  return (
    <div className={`edge-panel ${className}`} data-glow={glow}>
      {children}
    </div>
  );
}
