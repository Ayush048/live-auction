-- Append-only log of everything that happened to an auction. Backs replay-from-seq on
-- reconnect (Phase 2 SSE, Phase 4 WebSocket) and serves as the audit trail.
CREATE TABLE auction_events (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    auction_id uuid NOT NULL REFERENCES auctions (id) ON DELETE CASCADE,
    seq        bigint NOT NULL,
    type       text NOT NULL,
    payload    jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT auction_events_seq_unique UNIQUE (auction_id, seq)
);

CREATE INDEX auction_events_auction_seq_idx ON auction_events (auction_id, seq);
