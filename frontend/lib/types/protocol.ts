/**
 * Wire protocol shared with the Go backend.
 *
 * This file is the TypeScript half of the protocol. The Go half lives in
 * backend/internal/realtime/protocol.go and MUST be kept in sync with it.
 *
 * Conventions:
 *  - Money is integer cents, always named `*Cents`. Format only at the render layer.
 *  - Timestamps are RFC3339 strings. Parse with `new Date(s)` at the edge, do not store
 *    Date objects in the query cache.
 *  - Every server message carries `seq`, a per-auction monotonic counter. Discard any
 *    message whose seq is <= the highest already applied; on a gap, request a fresh
 *    snapshot. See docs/ARCHITECTURE.md §5.
 */

// ---------------------------------------------------------------------------
// Shared
// ---------------------------------------------------------------------------

export type AuctionStatus =
  | 'draft'
  | 'scheduled'
  | 'live'
  | 'ended_sold'
  | 'ended_unsold'
  | 'cancelled';

export interface AuctionState {
  id: string;
  title: string;
  status: AuctionStatus;
  currentPriceCents: number;
  minIncrementCents: number;
  minNextBidCents: number;
  bidCount: number;
  currentWinnerId?: string;
  currentWinnerName?: string;
  /** RFC3339 */
  startsAt: string;
  /** RFC3339. Mutable — anti-sniping extends it. */
  endsAt: string;
}

export interface BidSummary {
  id: string;
  bidderName: string;
  amountCents: number;
  /** RFC3339 */
  createdAt: string;
}

// ---------------------------------------------------------------------------
// Client -> server
// ---------------------------------------------------------------------------

export interface SubscribePayload {
  auctionId: string;
  /** Highest seq already applied. Omit or 0 to request a full snapshot. */
  lastSeq?: number;
}

export interface UnsubscribePayload {
  auctionId: string;
}

export interface PlaceBidPayload {
  auctionId: string;
  amountCents: number;
  /** Client-generated UUID. Makes retries safe and lets us reconcile optimistic updates. */
  idempotencyKey: string;
}

export type ClientMessage =
  | { type: 'subscribe'; payload: SubscribePayload }
  | { type: 'unsubscribe'; payload: UnsubscribePayload }
  | { type: 'place_bid'; payload: PlaceBidPayload }
  | { type: 'ping' };

export type ClientMessageType = ClientMessage['type'];

// ---------------------------------------------------------------------------
// Server -> client
// ---------------------------------------------------------------------------

export interface SnapshotPayload {
  auction: AuctionState;
  recentBids: BidSummary[];
  viewers: number;
}

export interface BidPlacedPayload {
  bidId: string;
  bidderName: string;
  amountCents: number;
  bidCount: number;
  minNextBidCents: number;
  /** May have moved since the last message if anti-sniping fired. */
  endsAt: string;
  createdAt: string;
  /** Present for the bidder's own client; used to confirm an optimistic bid. */
  idempotencyKey?: string;
}

export interface OutbidPayload {
  yourBidCents: number;
  currentPriceCents: number;
  minNextBidCents: number;
}

export interface ExtendedPayload {
  endsAt: string;
  extendedBySecs: number;
}

export interface EndedPayload {
  status: AuctionStatus;
  finalPriceCents: number;
  winnerName?: string;
  /** False means the reserve was never met, so there is no winner despite the bids. */
  reserveMet: boolean;
  endedAt: string;
}

export interface PresencePayload {
  viewers: number;
}

export type ErrorCode =
  | 'unauthorized'
  | 'not_found'
  | 'auction_closed'
  | 'bid_too_low'
  | 'self_bid'
  | 'rate_limited'
  | 'invalid_message'
  | 'internal';

export interface ErrorPayload {
  /** Branch on this, never on `message`. */
  code: ErrorCode;
  message: string;
  requestId?: string;
}

/** Fields present on every server message, regardless of type. */
interface ServerMessageBase {
  auctionId: string;
  seq: number;
  /** RFC3339. Use to maintain the clock offset for countdowns. */
  serverTime: string;
}

export type ServerMessage =
  | (ServerMessageBase & { type: 'snapshot'; payload: SnapshotPayload })
  | (ServerMessageBase & { type: 'started'; payload: AuctionState })
  | (ServerMessageBase & { type: 'bid_placed'; payload: BidPlacedPayload })
  | (ServerMessageBase & { type: 'outbid'; payload: OutbidPayload })
  | (ServerMessageBase & { type: 'extended'; payload: ExtendedPayload })
  | (ServerMessageBase & { type: 'ended'; payload: EndedPayload })
  | (ServerMessageBase & { type: 'presence'; payload: PresencePayload })
  | (ServerMessageBase & { type: 'error'; payload: ErrorPayload });

export type ServerMessageType = ServerMessage['type'];

// ---------------------------------------------------------------------------
// Parsing
// ---------------------------------------------------------------------------

const SERVER_MESSAGE_TYPES: ReadonlySet<string> = new Set([
  'snapshot',
  'started',
  'bid_placed',
  'outbid',
  'extended',
  'ended',
  'presence',
  'error',
]);

/**
 * Parses a raw frame into a ServerMessage.
 *
 * Returns null rather than throwing for anything unrecognised, so that a server deploying
 * a new message type does not break older clients. Callers should ignore nulls.
 */
export function parseServerMessage(raw: string): ServerMessage | null {
  let data: unknown;
  try {
    data = JSON.parse(raw);
  } catch {
    return null;
  }

  if (typeof data !== 'object' || data === null) return null;

  const msg = data as Record<string, unknown>;
  if (typeof msg.type !== 'string' || !SERVER_MESSAGE_TYPES.has(msg.type)) return null;
  if (typeof msg.auctionId !== 'string') return null;
  if (typeof msg.seq !== 'number') return null;
  if (typeof msg.serverTime !== 'string') return null;

  return data as ServerMessage;
}

/** Narrows a ServerMessage to a specific variant. */
export function isMessageOfType<T extends ServerMessageType>(
  msg: ServerMessage,
  type: T,
): msg is Extract<ServerMessage, { type: T }> {
  return msg.type === type;
}
