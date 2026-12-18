-- name: CreateAuction :one
INSERT INTO auctions (seller_id, title, description, image_url,
                      start_price_cents, min_increment_cents, reserve_price_cents,
                      current_price_cents, starts_at, ends_at, status)
VALUES (@seller_id, @title, @description, @image_url,
        @start_price_cents, @min_increment_cents, @reserve_price_cents,
        @start_price_cents, @starts_at, @ends_at, @status)
RETURNING *;

-- name: GetAuctionByID :one
SELECT sqlc.embed(a),
       seller.display_name AS seller_name,
       winner.display_name AS winner_name
FROM auctions a
JOIN users seller ON seller.id = a.seller_id
LEFT JOIN users winner ON winner.id = a.current_winner_id
WHERE a.id = @id;

-- name: GetAuctionForUpdate :one
-- Serializes concurrent bidders. The row lock is held for the remainder of the
-- transaction, which is why the bid transaction must stay short.
SELECT * FROM auctions
WHERE id = @id
FOR UPDATE;

-- name: ListAuctions :many
SELECT sqlc.embed(a),
       seller.display_name AS seller_name,
       winner.display_name AS winner_name
FROM auctions a
JOIN users seller ON seller.id = a.seller_id
LEFT JOIN users winner ON winner.id = a.current_winner_id
WHERE (sqlc.narg('status')::text IS NULL OR a.status = sqlc.narg('status')::text)
  AND (
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (a.created_at, a.id) <
       (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid)
  )
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg('row_limit');

-- name: UpdateAuctionAfterBid :one
-- Anti-sniping: a bid inside the final 30 seconds pushes the end time out, so
-- ends_at is mutable and Phase 5's close timer must be rescheduled when it moves.
UPDATE auctions
SET current_price_cents = @amount_cents,
    current_winner_id   = @bidder_id,
    bid_count           = bid_count + 1,
    version             = version + 1,
    seq                 = @seq,
    ends_at             = CASE
                              WHEN ends_at - now() < interval '30 seconds'
                              THEN now() + interval '30 seconds'
                              ELSE ends_at
                          END,
    updated_at          = now()
WHERE id = @id
RETURNING *;

-- name: BumpAuctionSeq :exec
-- Used when a bid also produces an extension event, which needs its own sequence
-- number so clients can tell the two apart.
UPDATE auctions SET seq = @seq WHERE id = @id;

-- name: ListDueAuctionIDs :many
-- Auctions whose end time has passed but which are still marked live.
SELECT id FROM auctions
WHERE status = 'live' AND ends_at <= now()
ORDER BY ends_at
LIMIT sqlc.arg('row_limit');

-- name: ListStartingAuctionIDs :many
SELECT id FROM auctions
WHERE status = 'scheduled' AND starts_at <= now()
ORDER BY starts_at
LIMIT sqlc.arg('row_limit');

-- name: ClaimAuctionForClose :one
-- SKIP LOCKED is what makes this safe with several instances running: two workers
-- never claim the same row, and neither waits on the other. Returning no row means
-- somebody else got there first, or the auction is no longer due.
SELECT * FROM auctions
WHERE id = @id AND status = 'live' AND ends_at <= now()
FOR UPDATE SKIP LOCKED;

-- name: ClaimAuctionForStart :one
SELECT * FROM auctions
WHERE id = @id AND status = 'scheduled' AND starts_at <= now()
FOR UPDATE SKIP LOCKED;

-- name: SetAuctionStatus :one
-- clear_winner drops the leading bidder when an auction closes without a sale. The
-- highest bid is still recorded in the bids table; it simply did not win anything, and
-- leaving the winner set would have the UI announce a winner for an unsold lot.
UPDATE auctions
SET status            = @status,
    seq               = @seq,
    current_winner_id = CASE WHEN @clear_winner::boolean THEN NULL ELSE current_winner_id END,
    version           = version + 1,
    updated_at        = now()
WHERE id = @id
RETURNING *;

-- name: ListImminentAuctions :many
-- Auctions ending soon enough to be worth a precise timer.
SELECT id, ends_at FROM auctions
WHERE status = 'live' AND ends_at > now() AND ends_at <= now() + @horizon::interval
ORDER BY ends_at
LIMIT sqlc.arg('row_limit');

-- name: SeedAuction :one
-- Re-running the seeder refreshes the schedule so previously-seeded auctions become
-- live again, without disturbing prices or bid counts.
INSERT INTO auctions (id, seller_id, title, description, image_url,
                      start_price_cents, min_increment_cents, reserve_price_cents,
                      current_price_cents, starts_at, ends_at, status)
VALUES (@id, @seller_id, @title, @description, @image_url,
        @start_price_cents, @min_increment_cents, @reserve_price_cents,
        @start_price_cents, @starts_at, @ends_at, @status)
ON CONFLICT (id) DO UPDATE
    SET starts_at = EXCLUDED.starts_at,
        ends_at   = EXCLUDED.ends_at,
        status    = EXCLUDED.status,
        updated_at = now()
RETURNING *;
