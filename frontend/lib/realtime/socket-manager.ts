"use client";

import { API_BASE, apiFetch } from "@/lib/api/client";
import { parseServerMessage, type ClientMessage, type ServerMessage } from "@/lib/types/protocol";

export type ConnectionStatus = "idle" | "connecting" | "connected" | "reconnecting" | "offline";

type Listener = (message: ServerMessage) => void;

interface Subscription {
  /** How many components currently want this auction. */
  refCount: number;
  /** Highest sequence number applied, used to resume after a reconnect. */
  lastSeq: number;
  listeners: Set<Listener>;
}

/** Close codes the server uses to say "do not just retry". */
const CLOSE_BAD_TICKET = 4001;
const CLOSE_TOO_MANY = 4002;

const MAX_BACKOFF_MS = 30_000;
const MAX_QUEUED = 20;
const HIDDEN_DISCONNECT_MS = 60_000;

function socketUrl(ticket: string): string {
  const url = new URL("/ws", API_BASE);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  url.searchParams.set("ticket", ticket);
  return url.toString();
}

/**
 * One WebSocket for the whole application.
 *
 * The catalogue renders a dozen live cards. A socket per card would be a dozen
 * handshakes and a dozen ping timers, and on HTTP/1.1 would collide with the browser's
 * six-connections-per-origin limit. Instead this multiplexes every auction over one
 * connection and reference-counts the subscriptions.
 */
class SocketManager {
  private socket: WebSocket | null = null;
  private status: ConnectionStatus = "idle";
  private readonly subscriptions = new Map<string, Subscription>();
  private readonly statusListeners = new Set<(status: ConnectionStatus) => void>();
  private queue: ClientMessage[] = [];
  private attempt = 0;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private hiddenTimer: ReturnType<typeof setTimeout> | null = null;
  private stopped = true;
  private connecting = false;

  /** Starts connecting. Safe to call repeatedly. */
  start(): void {
    if (!this.stopped) return;
    this.stopped = false;
    this.watchVisibility();
    void this.connect();
  }

  /** Closes the socket and clears state, e.g. on sign-out. */
  stop(): void {
    this.stopped = true;
    this.clearTimers();
    this.queue = [];
    this.socket?.close(1000, "client stopped");
    this.socket = null;
    this.setStatus("idle");
  }

  getStatus(): ConnectionStatus {
    return this.status;
  }

  onStatus(listener: (status: ConnectionStatus) => void): () => void {
    this.statusListeners.add(listener);
    return () => this.statusListeners.delete(listener);
  }

  /**
   * Registers interest in an auction. The returned function unsubscribes; the server
   * is only told once the last interested component has gone.
   */
  subscribe(auctionId: string, lastSeq: number, listener: Listener): () => void {
    let subscription = this.subscriptions.get(auctionId);

    if (!subscription) {
      subscription = { refCount: 0, lastSeq, listeners: new Set() };
      this.subscriptions.set(auctionId, subscription);
      this.send({ type: "subscribe", payload: { auctionId, lastSeq } });
    }

    subscription.refCount += 1;
    subscription.listeners.add(listener);

    return () => {
      const current = this.subscriptions.get(auctionId);
      if (!current) return;
      current.listeners.delete(listener);
      current.refCount -= 1;
      if (current.refCount <= 0) {
        this.subscriptions.delete(auctionId);
        this.send({ type: "unsubscribe", payload: { auctionId } });
      }
    };
  }

  /** Sends a message, queueing it if the socket is not open yet. */
  send(message: ClientMessage): void {
    if (this.socket?.readyState === WebSocket.OPEN) {
      this.socket.send(JSON.stringify(message));
      return;
    }
    // Bounded: a long outage should not accumulate a flood to replay on reconnect.
    if (this.queue.length < MAX_QUEUED) this.queue.push(message);
  }

  private setStatus(status: ConnectionStatus): void {
    if (this.status === status) return;
    this.status = status;
    for (const listener of this.statusListeners) listener(status);
  }

  private clearTimers(): void {
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
    if (this.hiddenTimer) clearTimeout(this.hiddenTimer);
    this.reconnectTimer = null;
    this.hiddenTimer = null;
  }

  private async connect(): Promise<void> {
    if (this.stopped || this.connecting) return;
    if (this.socket?.readyState === WebSocket.OPEN) return;

    this.connecting = true;
    this.setStatus(this.attempt === 0 ? "connecting" : "reconnecting");

    let ticket: string;
    try {
      // The WebSocket constructor cannot send an Authorization header, so the session
      // is exchanged for a single-use ticket that travels in the query string.
      const response = await apiFetch<{ ticket: string }>("/ws/ticket", { method: "POST" });
      ticket = response.ticket;
    } catch {
      this.connecting = false;
      this.scheduleReconnect();
      return;
    }

    if (this.stopped) {
      this.connecting = false;
      return;
    }

    const socket = new WebSocket(socketUrl(ticket));
    this.socket = socket;

    socket.onopen = () => {
      this.connecting = false;
      this.attempt = 0;
      this.setStatus("connected");

      // Resubscribe from where each auction left off, so the server replays only what
      // was missed rather than resending everything.
      for (const [auctionId, subscription] of this.subscriptions) {
        socket.send(JSON.stringify({ type: "subscribe", payload: { auctionId, lastSeq: subscription.lastSeq } }));
      }

      const queued = this.queue;
      this.queue = [];
      for (const message of queued) socket.send(JSON.stringify(message));
    };

    socket.onmessage = (event: MessageEvent<string>) => {
      const message = parseServerMessage(event.data);
      if (!message) return;
      this.dispatch(message);
    };

    socket.onclose = (event) => {
      this.connecting = false;
      this.socket = null;
      if (this.stopped) return;

      // Retrying instantly against these would just be rejected again.
      if (event.code === CLOSE_TOO_MANY) {
        this.attempt = Math.max(this.attempt, 4);
      } else if (event.code === CLOSE_BAD_TICKET) {
        this.attempt = Math.max(this.attempt, 1);
      }
      this.setStatus("reconnecting");
      this.scheduleReconnect();
    };

    socket.onerror = () => {
      // onclose always follows, which is where reconnection is handled.
    };
  }

  private dispatch(message: ServerMessage): void {
    const subscription = this.subscriptions.get(message.auctionId);
    if (!subscription) return;

    // Stale: already applied, typically an overlap after a reconnect replay.
    if (message.seq > 0 && message.seq <= subscription.lastSeq) return;

    // A gap means something was dropped. Resubscribing without a position forces a
    // fresh snapshot, which is cheaper and safer than guessing what was missed.
    if (message.type !== "snapshot" && message.seq > subscription.lastSeq + 1) {
      subscription.lastSeq = 0;
      this.send({ type: "subscribe", payload: { auctionId: message.auctionId, lastSeq: 0 } });
      return;
    }

    // Presence carries no sequence number; it must not move the cursor.
    if (message.seq > 0) subscription.lastSeq = message.seq;

    for (const listener of subscription.listeners) listener(message);
  }

  private scheduleReconnect(): void {
    if (this.stopped || this.reconnectTimer) return;

    const base = Math.min(1000 * 2 ** this.attempt, MAX_BACKOFF_MS);
    // Jitter matters: without it, every client reconnects in lockstep after a backend
    // restart and knocks it straight over again.
    const delay = base * (0.5 + Math.random() * 0.5);
    this.attempt += 1;

    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      void this.connect();
    }, delay);
  }

  private watchVisibility(): void {
    if (typeof document === "undefined") return;

    document.addEventListener("visibilitychange", () => {
      if (this.stopped) return;

      if (document.hidden) {
        // A backgrounded tab does not need a live socket, but closing it immediately
        // would churn on every tab switch.
        this.hiddenTimer = setTimeout(() => {
          this.socket?.close(1000, "tab hidden");
        }, HIDDEN_DISCONNECT_MS);
        return;
      }

      if (this.hiddenTimer) {
        clearTimeout(this.hiddenTimer);
        this.hiddenTimer = null;
      }
      if (!this.socket) {
        this.attempt = 0;
        void this.connect();
      }
    });
  }
}

export const socketManager = new SocketManager();
