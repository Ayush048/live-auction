package user

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const testSecret = "test-secret-at-least-32-bytes-long-ok"

// verifyOnly builds a token service for tests that never touch the database.
func verifyOnly(t *testing.T) *Tokens {
	t.Helper()
	tokens, err := NewTokens(nil, []byte(testSecret))
	if err != nil {
		t.Fatalf("NewTokens: %v", err)
	}
	return tokens
}

func TestNewTokensRejectsShortSecret(t *testing.T) {
	if _, err := NewTokens(nil, []byte("too-short")); err == nil {
		t.Fatal("expected an error for a short secret")
	}
	if _, err := NewTokens(nil, []byte(testSecret)); err != nil {
		t.Fatalf("unexpected error for a valid secret: %v", err)
	}
}

func TestVerifyAcceptsOwnToken(t *testing.T) {
	tokens := verifyOnly(t)
	id := uuid.New()

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   id.String(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		},
		DisplayName: "Rahul",
	}).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	gotID, gotName, err := tokens.Verify(signed)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if gotID != id || gotName != "Rahul" {
		t.Errorf("got (%s, %q), want (%s, %q)", gotID, gotName, id, "Rahul")
	}
}

// TestVerifyRejectsAlgNone covers the classic complete auth bypass: an attacker strips
// the signature and sets the algorithm to "none".
func TestVerifyRejectsAlgNone(t *testing.T) {
	tokens := verifyOnly(t)

	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uuid.New().String(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		},
	}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	if _, _, err := tokens.Verify(unsigned); err == nil {
		t.Fatal("alg=none token was accepted; this is a complete auth bypass")
	}
}

func TestVerifyRejectsBadTokens(t *testing.T) {
	tokens := verifyOnly(t)

	wrongSecret, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uuid.New().String(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		},
	}).SignedString([]byte("another-secret-that-is-long-enough-32"))

	expired, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uuid.New().String(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
		},
	}).SignedString([]byte(testSecret))

	notAUUID, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "not-a-uuid",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		},
	}).SignedString([]byte(testSecret))

	tampered := strings.TrimSuffix(expired, "x") + base64.RawURLEncoding.EncodeToString([]byte("x"))

	for name, token := range map[string]string{
		"signed with another secret": wrongSecret,
		"expired":                    expired,
		"subject is not a uuid":      notAUUID,
		"tampered signature":         tampered,
		"empty":                      "",
		"garbage":                    "not.a.token",
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := tokens.Verify(token); err == nil {
				t.Error("token was accepted but should have been rejected")
			}
		})
	}
}

func TestHashTokenIsStableAndNotPlaintext(t *testing.T) {
	const token = "a-refresh-token"
	first, second := hashToken(token), hashToken(token)

	if string(first) != string(second) {
		t.Error("hashToken is not deterministic")
	}
	if len(first) != 32 {
		t.Errorf("hash length = %d, want 32", len(first))
	}
	if strings.Contains(string(first), token) {
		t.Error("hash contains the plaintext token")
	}
	if string(hashToken("different")) == string(first) {
		t.Error("different tokens hashed to the same value")
	}
}
