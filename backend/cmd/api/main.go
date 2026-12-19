package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"liveauction/internal/bid"
	"liveauction/internal/config"
	"liveauction/internal/db"
	"liveauction/internal/db/gen"
	"liveauction/internal/httpapi"
	"liveauction/internal/lifecycle"
	"liveauction/internal/realtime"
	"liveauction/internal/user"
)

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := httpapi.NewRequestLogger(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := db.Open(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer func() {
		log.Info("closing database pool")
		pool.Close()
		log.Info("shutdown complete")
	}()
	queries := gen.New(pool)
	bus := realtime.NewMemoryBus()
	tokens, err := user.NewTokens(queries, cfg.JWTSecret)
	if err != nil {
		return err
	}

	source := realtime.NewSource(queries)
	bids := bid.NewService(pool)

	hub := realtime.NewHub(log)
	publisher := realtime.NewPublisher(hub, bus)
	closer := lifecycle.NewCloser(pool, queries, publisher, log)
	hubDone := make(chan struct{})
	go func() {
		defer close(hubDone)
		hub.Run(ctx)
	}()

	lifecycleDone := make(chan struct{})
	go func() {
		defer close(lifecycleDone)
		closer.Run(ctx)
	}()
	handler := httpapi.Router(httpapi.Deps{
		Log:            log,
		AllowedOrigins: cfg.AllowedOrigins,
		Ping:           pool.Ping,
		Queries:        queries,
		Bids:           bids,
		Publisher:      publisher,
		Closer:         closer,
		SSE:            realtime.NewSSE(bus, source, log),
		WS:             realtime.NewServer(hub, source, bids, publisher, realtime.NewTickets(), cfg.AllowedOrigins, log),
		Users:          user.NewService(queries),
		Tokens:         tokens,
		Production:     cfg.Env == "prod",
		PprofEnabled:   cfg.PprofEnabled,
		MetricsToken:   cfg.MetricsToken,
	})
	srv := &http.Server{Addr: ":" + cfg.Port, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Info("starting API", "address", srv.Addr, "environment", cfg.Env)
	select {
	case err := <-done:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		log.Info("shutdown requested, draining HTTP")
	}
	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(drain); err != nil {
		return fmt.Errorf("drain HTTP: %w", err)
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("stop HTTP: %w", err)
	}
	log.Info("HTTP stopped")

	// The hub closes every socket when ctx is cancelled; wait for it so shutdown does
	// not race the clients still being torn down.
	<-hubDone
	log.Info("hub stopped")

	<-lifecycleDone
	log.Info("lifecycle stopped")
	return nil
}

func main() {
	if err := run(); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("API failed", "error", err)
		os.Exit(1)
	}
}
