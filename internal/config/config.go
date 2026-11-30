package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	Addr          string
	DatabaseURL   string
	JWTSecret     string
	TokenLifetime time.Duration
}

func Load() (Config, error) {
	c := Config{
		Addr:          strings.TrimSpace(os.Getenv("LISTEN_ADDR")),
		DatabaseURL:   strings.TrimSpace(os.Getenv("DATABASE_URL")),
		JWTSecret:     os.Getenv("JWT_SECRET"),
		TokenLifetime: 24 * time.Hour,
	}
	if c.Addr == "" {
		c.Addr = ":8080"
	}
	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if len(c.JWTSecret) < 32 || strings.TrimSpace(c.JWTSecret) == "" {
		return Config{}, fmt.Errorf("JWT_SECRET is required and must be at least 32 bytes")
	}
	if raw := strings.TrimSpace(os.Getenv("TOKEN_LIFETIME")); raw != "" {
		ttl, err := time.ParseDuration(raw)
		if err != nil || ttl < time.Second {
			return Config{}, fmt.Errorf("TOKEN_LIFETIME must be a Go duration of at least 1s")
		}
		c.TokenLifetime = ttl
	}
	return c, nil
}
