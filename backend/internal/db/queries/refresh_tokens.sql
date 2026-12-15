-- name: InsertRefreshToken :one
INSERT INTO refresh_tokens (user_id, token_hash, family_id, expires_at)
VALUES (@user_id, @token_hash, @family_id, @expires_at)
RETURNING *;

-- name: GetRefreshToken :one
-- Looked up by hash; the plaintext token is never stored.
SELECT sqlc.embed(t), sqlc.embed(u)
FROM refresh_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.token_hash = @token_hash;

-- name: RevokeRefreshToken :exec
UPDATE refresh_tokens
SET revoked_at = now()
WHERE id = @id AND revoked_at IS NULL;

-- name: RevokeRefreshTokenFamily :execrows
-- Used when an already-revoked token is presented again, which means it leaked.
UPDATE refresh_tokens
SET revoked_at = now()
WHERE family_id = @family_id AND revoked_at IS NULL;

-- name: DeleteExpiredRefreshTokens :execrows
DELETE FROM refresh_tokens WHERE expires_at < now();
