"use client";

import type { ServerMessage } from "@/lib/types/protocol";

type Flush = (messages: ServerMessage[]) => void;

/**
 * Batches incoming events into one update per animation frame.
 *
 * A busy auction emits several events a second, and the catalogue shows a dozen of
 * them at once. Applied one at a time that is thirty-odd React renders a second, each
 * firing a glow animation — which drops frames, and dropped frames on this UI look
 * worse than no animation at all. Six events arriving in one frame should become one
 * render showing the final price.
 *
 * Falls back to a timeout where requestAnimationFrame does not exist (server render,
 * and backgrounded tabs where rAF stops firing entirely).
 */
export class EventBuffer {
  private pending: ServerMessage[] = [];
  private frame: number | null = null;
  private timer: ReturnType<typeof setTimeout> | null = null;

  constructor(private readonly flush: Flush) {}

  push(message: ServerMessage): void {
    this.pending.push(message);
    this.schedule();
  }

  /** Applies anything buffered and cancels the pending frame. */
  drain(): void {
    this.cancel();
    if (this.pending.length === 0) return;
    const batch = this.pending;
    this.pending = [];
    this.flush(batch);
  }

  dispose(): void {
    this.cancel();
    this.pending = [];
  }

  private schedule(): void {
    if (this.frame !== null || this.timer !== null) return;

    if (typeof requestAnimationFrame === "function") {
      this.frame = requestAnimationFrame(() => {
        this.frame = null;
        this.drain();
      });
      return;
    }

    // A hidden tab stops firing rAF, so events would otherwise queue up unbounded
    // until the user came back.
    this.timer = setTimeout(() => {
      this.timer = null;
      this.drain();
    }, 100);
  }

  private cancel(): void {
    if (this.frame !== null) {
      cancelAnimationFrame(this.frame);
      this.frame = null;
    }
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
  }
}
