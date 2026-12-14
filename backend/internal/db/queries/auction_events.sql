-- name: InsertAuctionEvent :one
INSERT INTO auction_events (auction_id, seq, type, payload)
VALUES (@auction_id, @seq, @type, @payload)
RETURNING *;

-- name: GetEventsSince :many
-- Replay for a reconnecting client. Used by SSE in Phase 2 and WebSocket in Phase 4.
SELECT * FROM auction_events
WHERE auction_id = @auction_id AND seq > @since_seq
ORDER BY seq
LIMIT sqlc.arg('row_limit');
