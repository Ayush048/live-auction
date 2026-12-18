// Package testsupport provides the database plumbing shared by integration tests.
//
// Tests exercise row locking, SKIP LOCKED and real transactions, none of which can be
// faked, so they need a live Postgres. They must never run against the development
// database: a test suite that creates and deletes accounts will quietly destroy the
// data you were looking at.
package testsupport

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// defaultURL is the database created by docker/initdb and `make db-setup`.
const defaultURL = "postgres://liveauction:devpassword@localhost:5432/liveauction_test?sslmode=disable"

// requiredSuffix guards against pointing the suite at development data. Anything that
// is not obviously a test database is refused rather than cleaned up afterwards.
const requiredSuffix = "_test"

// DatabaseURL resolves which database the tests should use.
//
// TEST_DATABASE_URL wins so CI can point somewhere specific. DATABASE_URL is
// deliberately ignored: it is the development database, and honouring it is exactly
// the mistake this package exists to prevent.
func DatabaseURL(t *testing.T) string {
	t.Helper()

	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		raw = defaultURL
	}

	name, err := databaseName(raw)
	if err != nil {
		t.Fatalf("TEST_DATABASE_URL is not a valid connection string: %v", err)
	}
	if !strings.HasSuffix(name, requiredSuffix) {
		t.Fatalf(
			"refusing to run tests against database %q: the name must end in %q.\n"+
				"These tests create and delete rows; pointing them at development data destroys it.\n"+
				"Run `make db-setup` and leave TEST_DATABASE_URL unset, or set it to a %q database.",
			name, requiredSuffix, requiredSuffix,
		)
	}
	return raw
}

// Pool opens a connection pool to the test database, skipping the test when Postgres
// is unreachable so a developer without Docker running still gets a useful result from
// the pure unit tests.
func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, DatabaseURL(t))
	if err != nil {
		t.Skipf("test database unavailable: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("test database unavailable (run `make db-setup`): %v", err)
	}

	t.Cleanup(pool.Close)
	return pool
}

func databaseName(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	name := strings.TrimPrefix(parsed.Path, "/")
	if name == "" {
		return "", fmt.Errorf("connection string has no database name")
	}
	return name, nil
}
