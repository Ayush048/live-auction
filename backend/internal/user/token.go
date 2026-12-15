package user

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"liveauction/internal/db/gen"
)

const (
	// Short-lived on purpose: an access token cannot be revoked, so its blast radius is
	// bounded by its lifetime. The refresh token is the revocable half.
	AccessTokenTTL  = 15 * time.Minute
	RefreshTokenTTL = 30 * 24 * time.Hour

	refreshTokenBytes = 32
	minSecretLength   = 32
)

var (
	ErrInvalidToken = errors.New("invalid or expired token")

	// ErrTokenReuse means an already-revoked refresh token was presented. That should
	// be impossible for a well-behaved client, so it is treated as theft.
	ErrTokenReuse = errors.New("refresh token reuse detected")
)

// Claims is the access token payload.
type Claims struct {
	jwt.RegisteredClaims
	DisplayName string `json:"name"`
}

// Tokens issues and rotates credentials.
type Tokens struct {
	queries *gen.Queries
	secret  []byte
}

// NewTokens builds the token service. The secret must be at least 32 bytes.
func NewTokens(queries *gen.Queries, secret []byte) (*Tokens, error) {
	if len(secret) < minSecretLength {
		return nil, fmt.Errorf("jwt secret must be at least %d bytes, got %d", minSecretLength, len(secret))
	}
	return &Tokens{queries: queries, secret: secret}, nil
}

// Issued is a fresh credential pair.
type Issued struct {
	Access       string
	AccessExpiry time.Time

	// Refresh is the only time the plaintext exists; the database stores a hash.
	Refresh       string
	RefreshExpiry time.Time
}

// Issue mints a new pair and starts a new token family.
func (t *Tokens) Issue(ctx context.Context, account gen.User) (Issued, error) {
	return t.issue(ctx, account, uuid.New())
}

func (t *Tokens) issue(ctx context.Context, account gen.User, family uuid.UUID) (Issued, error) {
	now := time.Now().UTC()
	accessExpiry := now.Add(AccessTokenTTL)

	access, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   account.ID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(accessExpiry),
		},
		DisplayName: account.DisplayName,
	}).SignedString(t.secret)
	if err != nil {
		return Issued{}, fmt.Errorf("sign access token: %w", err)
	}

	raw := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return Issued{}, fmt.Errorf("generate refresh token: %w", err)
	}
	refresh := base64.RawURLEncoding.EncodeToString(raw)
	refreshExpiry := now.Add(RefreshTokenTTL)

	if _, err := t.queries.InsertRefreshToken(ctx, gen.InsertRefreshTokenParams{
		UserID:    account.ID,
		TokenHash: hashToken(refresh),
		FamilyID:  family,
		ExpiresAt: refreshExpiry,
	}); err != nil {
		return Issued{}, fmt.Errorf("store refresh token: %w", err)
	}

	return Issued{
		Access:        access,
		AccessExpiry:  accessExpiry,
		Refresh:       refresh,
		RefreshExpiry: refreshExpiry,
	}, nil
}

// Rotate exchanges a refresh token for a new pair and revokes the one presented.
//
// Presenting a token that was already revoked means it leaked: the legitimate client
// rotated it, so whoever holds this copy should not have it. The entire family is
// revoked, which logs out the attacker and the real user together — deliberately, since
// there is no way to tell which one is calling.
func (t *Tokens) Rotate(ctx context.Context, presented string) (gen.User, Issued, error) {
	row, err := t.queries.GetRefreshToken(ctx, hashToken(presented))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.User{}, Issued{}, ErrInvalidToken
		}
		return gen.User{}, Issued{}, fmt.Errorf("look up refresh token: %w", err)
	}

	if row.RefreshToken.RevokedAt != nil {
		if _, err := t.queries.RevokeRefreshTokenFamily(ctx, row.RefreshToken.FamilyID); err != nil {
			return gen.User{}, Issued{}, fmt.Errorf("revoke token family: %w", err)
		}
		return gen.User{}, Issued{}, ErrTokenReuse
	}

	if time.Now().UTC().After(row.RefreshToken.ExpiresAt) {
		return gen.User{}, Issued{}, ErrInvalidToken
	}

	if err := t.queries.RevokeRefreshToken(ctx, row.RefreshToken.ID); err != nil {
		return gen.User{}, Issued{}, fmt.Errorf("revoke refresh token: %w", err)
	}

	issued, err := t.issue(ctx, row.User, row.RefreshToken.FamilyID)
	if err != nil {
		return gen.User{}, Issued{}, err
	}
	return row.User, issued, nil
}

// Revoke invalidates a refresh token at logout. An unknown token is not an error: the
// caller is logged out either way.
func (t *Tokens) Revoke(ctx context.Context, presented string) error {
	row, err := t.queries.GetRefreshToken(ctx, hashToken(presented))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("look up refresh token: %w", err)
	}
	if err := t.queries.RevokeRefreshToken(ctx, row.RefreshToken.ID); err != nil {
		return fmt.Errorf("revoke refresh token: %w", err)
	}
	return nil
}

// Verify parses and validates an access token.
func (t *Tokens) Verify(token string) (uuid.UUID, string, error) {
	parsed, err := jwt.ParseWithClaims(token, &Claims{}, func(candidate *jwt.Token) (any, error) {
		// Without this check an attacker can present `alg: none`, or an RS256 token
		// verified against our secret as its public key. Both are complete bypasses.
		if _, ok := candidate.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method %q", candidate.Header["alg"])
		}
		return t.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return uuid.Nil, "", ErrInvalidToken
	}

	claims, ok := parsed.Claims.(*Claims)
	if !ok || !parsed.Valid {
		return uuid.Nil, "", ErrInvalidToken
	}
	id, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.Nil, "", ErrInvalidToken
	}
	return id, claims.DisplayName, nil
}

// PurgeExpired deletes refresh tokens that are past their expiry.
func (t *Tokens) PurgeExpired(ctx context.Context) (int64, error) {
	return t.queries.DeleteExpiredRefreshTokens(ctx)
}

// hashToken returns the SHA-256 of a refresh token.
//
// SHA-256 rather than bcrypt because the input is 32 bytes of entropy from a CSPRNG,
// not a human-chosen password: there is nothing to brute force, and refresh happens
// often enough that a deliberately slow hash would be a real cost.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
