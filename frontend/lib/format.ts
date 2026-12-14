const currency = new Intl.NumberFormat("en-IN", {
  style: "currency",
  currency: "INR",
  maximumFractionDigits: 0,
});

/** Formats integer cents for display. Money is only ever converted at this boundary. */
export function formatCents(cents: number): string {
  return currency.format(Math.round(cents / 100));
}

/**
 * Formats a duration as a countdown.
 *
 * Under a day it is HH:MM:SS so the seconds are watchable; beyond that the seconds are
 * noise, so it degrades to days and hours.
 */
export function formatRemaining(ms: number): string {
  if (ms <= 0) return "00:00:00";

  const totalSeconds = Math.floor(ms / 1000);
  const days = Math.floor(totalSeconds / 86_400);
  const hours = Math.floor((totalSeconds % 86_400) / 3_600);
  const minutes = Math.floor((totalSeconds % 3_600) / 60);
  const seconds = totalSeconds % 60;

  if (days > 0) return `${days}d ${String(hours).padStart(2, "0")}h`;

  return [hours, minutes, seconds].map((part) => String(part).padStart(2, "0")).join(":");
}

export function relativeTime(iso: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - Date.parse(iso)) / 1000));
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3_600) return `${Math.floor(seconds / 60)}m`;
  if (seconds < 86_400) return `${Math.floor(seconds / 3_600)}h`;
  return `${Math.floor(seconds / 86_400)}d`;
}
