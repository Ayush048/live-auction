// Package db manages PostgreSQL connections.
package db

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Open builds the PostgreSQL pool.
//
// A malformed connection string is fatal, but an unreachable database is not: the pool
// connects lazily and is returned regardless, so the API still serves /healthz while the
// database is waking. Readiness is reported by /readyz until the first ping succeeds.
func Open(ctx context.Context, databaseURL string, log *slog.Logger) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database configuration: %w", err)
	}
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	ping, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(ping); err != nil {
		log.WarnContext(ctx, "database unreachable at startup, serving as unready", "error", err)
	}
	return pool, nil
}
