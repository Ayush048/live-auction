-- name: InsertBid :one
INSERT INTO bids (auction_id, bidder_id, amount_cents, idempotency_key, seq)
VALUES (@auction_id, @bidder_id, @amount_cents, @idempotency_key, @seq)
RETURNING *;

-- name: GetBidByIdempotencyKey :one
-- A retry after a network blip finds the original bid and returns it rather than
-- placing a second one.
SELECT * FROM bids
WHERE auction_id = @auction_id AND idempotency_key = @idempotency_key;

-- name: ListBidsForAuction :many
SELECT sqlc.embed(b), u.display_name AS bidder_name
FROM bids b
JOIN users u ON u.id = b.bidder_id
WHERE b.auction_id = @auction_id
ORDER BY b.created_at DESC, b.id DESC
LIMIT sqlc.arg('row_limit');

-- name: CountBidsForAuction :one
SELECT count(*) FROM bids WHERE auction_id = @auction_id;
