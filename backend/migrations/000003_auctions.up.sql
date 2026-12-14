CREATE TABLE auctions (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seller_id           uuid NOT NULL REFERENCES users (id),
    title               text NOT NULL,
    description         text NOT NULL DEFAULT '',
    image_url           text,

    -- All money is integer cents. Never floats.
    start_price_cents   bigint NOT NULL CHECK (start_price_cents > 0),
    min_increment_cents bigint NOT NULL CHECK (min_increment_cents > 0),
    reserve_price_cents bigint CHECK (reserve_price_cents IS NULL OR reserve_price_cents > 0),
    current_price_cents bigint NOT NULL CHECK (current_price_cents > 0),

    current_winner_id   uuid REFERENCES users (id),
    bid_count           integer NOT NULL DEFAULT 0 CHECK (bid_count >= 0),

    starts_at           timestamptz NOT NULL,
    ends_at             timestamptz NOT NULL,

    status              text NOT NULL DEFAULT 'scheduled'
                        CHECK (status IN ('draft', 'scheduled', 'live',
                                          'ended_sold', 'ended_unsold', 'cancelled')),

    -- Per-auction monotonic event counter. Allocated inside the bid transaction and
    -- used by clients to discard stale events and detect gaps.
    seq                 bigint NOT NULL DEFAULT 0 CHECK (seq >= 0),
    version             bigint NOT NULL DEFAULT 0 CHECK (version >= 0),

    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT auctions_ends_after_start CHECK (ends_at > starts_at)
);

-- The closer's claim query in Phase 5.
CREATE INDEX auctions_status_ends_at_idx ON auctions (status, ends_at);

-- Catalogue listing, newest first.
CREATE INDEX auctions_status_created_at_idx ON auctions (status, created_at DESC, id DESC);
