"use client";

import { useConnectionStatus } from "@/lib/realtime/useAuctionRealtime";

const labels: Record<string, { text: string; dot: string; tone: string }> = {
  connected: { text: "Live", dot: "bg-accent live-pulse", tone: "text-text-muted" },
  connecting: { text: "Connecting…", dot: "bg-warn", tone: "text-warn" },
  reconnecting: { text: "Reconnecting…", dot: "bg-warn live-pulse", tone: "text-warn" },
  offline: { text: "Offline", dot: "bg-down", tone: "text-down" },
  idle: { text: "", dot: "", tone: "" },
};

/**
 * Shows whether the live connection is healthy.
 *
 * Without this, a dropped socket looks identical to an auction where nobody is bidding,
 * which is the difference between "quiet" and "broken".
 */
export function ConnectionStatus({ enabled }: { enabled: boolean }) {
  const status = useConnectionStatus();
  if (!enabled || status === "idle") return null;

  const label = labels[status];
  return (
    <span className={`inline-flex items-center gap-1.5 text-xs ${label.tone}`}>
      <span aria-hidden="true" className={`size-1.5 rounded-full ${label.dot}`} />
      {label.text}
    </span>
  );
}
