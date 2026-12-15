package user_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"liveauction/internal/db/gen"
	"liveauction/internal/user"
)

func testQueries(t *testing.T) (*gen.Queries, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://liveauction:devpassword@localhost:5432/liveauction?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(pool.Close)
	return gen.New(pool), pool
}

type fixture struct {
	users  *user.Service
	tokens *user.Tokens
	pool   *pgxpool.Pool
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	queries, pool := testQueries(t)
	tokens, err := user.NewTokens(queries, []byte("test-secret-at-least-32-bytes-long-ok"))
	if err != nil {
		t.Fatalf("NewTokens: %v", err)
	}
	return &fixture{users: user.NewService(queries), tokens: tokens, pool: pool}
}

// register creates an account and schedules its removal.
func (f *fixture) register(t *testing.T, password string) gen.User {
	t.Helper()
	email := "auth-" + uuid.NewString() + "@test.local"
	created, err := f.users.Register(context.Background(), email, password, "Tester")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", created.ID)
	})
	return created
}

func TestRegisterAndAuthenticate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const password = "correct-horse-battery"

	created := f.register(t, password)

	if created.PasswordHash == password {
		t.Fatal("password stored in plaintext")
	}
	if len(created.PasswordHash) < 50 {
		t.Errorf("password hash looks wrong: %q", created.PasswordHash)
	}

	found, err := f.users.Authenticate(ctx, created.Email, password)
	if err != nil {
		t.Fatalf("Authenticate with the right password: %v", err)
	}
	if found.ID != created.ID {
		t.Errorf("authenticated as %s, want %s", found.ID, created.ID)
	}

	if _, err := f.users.Authenticate(ctx, created.Email, "wrong-password"); !errors.Is(err, user.ErrInvalidCredentials) {
		t.Errorf("wrong password gave %v, want ErrInvalidCredentials", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	existing := f.register(t, "a-good-password")

	tests := map[string]struct {
		email, password, name string
		want                  error
	}{
		"duplicate email": {existing.Email, "a-good-password", "Tester", user.ErrEmailTaken},
		"invalid email":   {"not-an-email", "a-good-password", "Tester", user.ErrInvalidEmail},
		"short password":  {"x-" + uuid.NewString() + "@test.local", "short", "Tester", user.ErrWeakPassword},
		"blank name":      {"y-" + uuid.NewString() + "@test.local", "a-good-password", "  ", user.ErrDisplayNameInvalid},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := f.users.Register(ctx, tc.email, tc.password, tc.name); !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// TestAuthenticateDoesNotRevealKnownEmails checks that an unknown address and a wrong
// password are indistinguishable, in both the error and roughly in timing. Without the
// decoy hash the unknown-email path returns far faster and leaks which users exist.
func TestAuthenticateDoesNotRevealKnownEmails(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	created := f.register(t, "a-good-password")

	measure := func(email string) time.Duration {
		start := time.Now()
		_, err := f.users.Authenticate(ctx, email, "definitely-wrong")
		if !errors.Is(err, user.ErrInvalidCredentials) {
			t.Fatalf("got %v, want ErrInvalidCredentials", err)
		}
		return time.Since(start)
	}

	known := measure(created.Email)
	unknown := measure("absent-" + uuid.NewString() + "@test.local")

	ratio := float64(known) / float64(unknown)
	if ratio > 4 || ratio < 0.25 {
		t.Errorf("timing differs too much: known=%v unknown=%v (ratio %.2f)", known, unknown, ratio)
	}
}

func TestTokenRotation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	account := f.register(t, "a-good-password")

	first, err := f.tokens.Issue(ctx, account)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if first.Access == "" || first.Refresh == "" {
		t.Fatal("Issue returned an empty token")
	}

	rotated, second, err := f.tokens.Rotate(ctx, first.Refresh)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if rotated.ID != account.ID {
		t.Errorf("rotated into user %s, want %s", rotated.ID, account.ID)
	}
	if second.Refresh == first.Refresh {
		t.Error("rotation reissued the same refresh token")
	}

	if _, _, err := f.tokens.Verify(second.Access); err != nil {
		t.Errorf("new access token did not verify: %v", err)
	}
}

// TestTokenReuseRevokesFamily is the stolen-token case: the legitimate client already
// rotated, so a second use of the old token means someone else has a copy.
func TestTokenReuseRevokesFamily(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	account := f.register(t, "a-good-password")

	first, err := f.tokens.Issue(ctx, account)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	_, second, err := f.tokens.Rotate(ctx, first.Refresh)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	// Replaying the already-rotated token.
	if _, _, err := f.tokens.Rotate(ctx, first.Refresh); !errors.Is(err, user.ErrTokenReuse) {
		t.Fatalf("reuse gave %v, want ErrTokenReuse", err)
	}

	// The whole family is now dead, including the token the real client holds.
	if _, _, err := f.tokens.Rotate(ctx, second.Refresh); err == nil {
		t.Error("the current token still works after a reuse was detected")
	}
}

func TestRevokeAndUnknownTokens(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	account := f.register(t, "a-good-password")

	issued, err := f.tokens.Issue(ctx, account)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if err := f.tokens.Revoke(ctx, issued.Refresh); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, _, err := f.tokens.Rotate(ctx, issued.Refresh); err == nil {
		t.Error("a revoked token was accepted")
	}

	// Logging out with a token we have never seen is not an error.
	if err := f.tokens.Revoke(ctx, "never-issued"); err != nil {
		t.Errorf("revoking an unknown token: %v", err)
	}
	if _, _, err := f.tokens.Rotate(ctx, "never-issued"); !errors.Is(err, user.ErrInvalidToken) {
		t.Errorf("unknown token gave %v, want ErrInvalidToken", err)
	}
}
