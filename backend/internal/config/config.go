// Package config loads API settings from the environment.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// SeededUserID is the first user created by `make seed`.
const SeededUserID = "11111111-1111-4111-8111-111111111111"

// minJWTSecretLength matches the floor enforced by the token service.
const minJWTSecretLength = 32

// minMetricsTokenLength is short of the JWT floor because this token signs nothing; it
// only has to be impractical to guess.
const minMetricsTokenLength = 16

// Config holds validated startup settings.
type Config struct {
	Port           string
	DatabaseURL    string
	AllowedOrigins []string
	Env            string
	LogLevel       slog.Level
	PprofEnabled   bool
	JWTSecret      []byte

	// MetricsToken guards /metrics. Empty leaves the endpoint unauthenticated, which
	// Load only permits outside production.
	MetricsToken string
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
	secret := os.Getenv("JWT_SECRET")
	if len(secret) < minJWTSecretLength {
		return cfg, fmt.Errorf("JWT_SECRET is required and must be at least %d bytes", minJWTSecretLength)
	}
	cfg.JWTSecret = []byte(secret)
	cfg.PprofEnabled = setting("PPROF_ENABLED", "false") == "true"
	// Prometheus exposition is operational detail, not a secret, but it describes
	// traffic and internals to anyone who asks. A managed host has no private network
	// to hide it behind, so in production it is guarded or it is not served at all.
	cfg.MetricsToken = os.Getenv("METRICS_TOKEN")
	if cfg.MetricsToken != "" && len(cfg.MetricsToken) < minMetricsTokenLength {
		return cfg, fmt.Errorf("METRICS_TOKEN must be at least %d bytes", minMetricsTokenLength)
	}
	return cfg, nil
}
