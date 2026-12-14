CREATE TABLE bids (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    auction_id      uuid NOT NULL REFERENCES auctions (id) ON DELETE CASCADE,
    bidder_id       uuid NOT NULL REFERENCES users (id),
    amount_cents    bigint NOT NULL CHECK (amount_cents > 0),

    -- Client-generated. The unique index below is what makes a retry after a network
    -- blip return the original bid instead of placing a second one.
    idempotency_key text NOT NULL,

    seq             bigint NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT bids_idempotency_unique UNIQUE (auction_id, idempotency_key)
);

CREATE INDEX bids_auction_created_at_idx ON bids (auction_id, created_at DESC);
