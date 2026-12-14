// Package config loads API settings from the environment.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// SeededUserID is the first user created by `make seed`. It is the fallback bidder for
// the Phase 1 debug header.
//
// TODO(phase-3): remove along with X-Debug-User-ID once authentication exists.
const SeededUserID = "11111111-1111-4111-8111-111111111111"

// Config holds validated startup settings.
type Config struct {
	Port           string
	DatabaseURL    string
	AllowedOrigins []string
	Env            string
	LogLevel       slog.Level
	PprofEnabled   bool
	DebugUserID    uuid.UUID
}

func setting(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// Load reads and validates the API configuration.
func Load() (Config, error) {
	cfg := Config{Port: setting("PORT", "8080"), DatabaseURL: os.Getenv("DATABASE_URL"), Env: setting("APP_ENV", "dev")}
	if cfg.DatabaseURL == "" {
		return cfg, fmt.Errorf("DATABASE_URL is required")
	}
	port, err := strconv.Atoi(cfg.Port)
	if err != nil || port < 1 || port > 65535 {
		return cfg, fmt.Errorf("PORT must be between 1 and 65535")
	}
	if cfg.Env != "dev" && cfg.Env != "prod" {
		return cfg, fmt.Errorf("APP_ENV must be dev or prod")
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(setting("LOG_LEVEL", "info"))); err != nil {
		return cfg, fmt.Errorf("LOG_LEVEL: %w", err)
	}
	for _, raw := range strings.Split(setting("ALLOWED_ORIGINS", "http://localhost:3000"), ",") {
		origin := strings.TrimSpace(raw)
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || origin != u.Scheme+"://"+u.Host {
			return cfg, fmt.Errorf("ALLOWED_ORIGINS requires HTTP origins")
		}
		cfg.AllowedOrigins = append(cfg.AllowedOrigins, origin)
	}
	debugUserID, err := uuid.Parse(setting("DEBUG_USER_ID", SeededUserID))
	if err != nil {
		return cfg, fmt.Errorf("DEBUG_USER_ID must be a UUID: %w", err)
	}
	cfg.DebugUserID = debugUserID
	cfg.PprofEnabled = setting("PPROF_ENABLED", "false") == "true"
	return cfg, nil
}
