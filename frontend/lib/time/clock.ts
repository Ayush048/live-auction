"use client";

import { useEffect, useState } from "react";

/**
 * A clock that ticks on server time.
 *
 * Countdowns must never run against the raw local clock: a user whose laptop is four
 * minutes fast would watch auctions end early. Every API response carries `serverTime`,
 * from which we derive an offset and apply it to `Date.now()`.
 *
 * One interval drives every subscriber. Twelve independent intervals drift apart from
 * each other and the mismatched seconds are visible across a grid of cards.
 */

let offsetMs = 0;
const listeners = new Set<(now: number) => void>();
let timer: ReturnType<typeof setInterval> | null = null;

/** Records the offset between server time and this machine's clock. */
export function syncServerTime(serverTime: string): void {
  const parsed = Date.parse(serverTime);
  if (!Number.isNaN(parsed)) {
    offsetMs = parsed - Date.now();
  }
}

export function serverNow(): number {
  return Date.now() + offsetMs;
}

function ensureTicking(): void {
  if (timer !== null) return;
  timer = setInterval(() => {
    const now = serverNow();
    for (const listener of listeners) listener(now);
  }, 1000);
}

/**
 * Returns the current server time, re-rendering once a second.
 *
 * `initialNow` is used for the server render and the first client render so that
 * hydration matches; the live value takes over immediately afterwards.
 */
export function useServerNow(initialNow: number): number {
  const [now, setNow] = useState(initialNow);

  useEffect(() => {
    const listener = (value: number) => setNow(value);
    listeners.add(listener);
    ensureTicking();
    // No immediate sync: `initialNow` is already server time as of this render, and the
    // first tick corrects any drift within a second.

    return () => {
      listeners.delete(listener);
      if (listeners.size === 0 && timer !== null) {
        clearInterval(timer);
        timer = null;
      }
    };
  }, []);

  return now;
}
