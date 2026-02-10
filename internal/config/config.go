package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config contains runtime configuration for the signaling server.
type Config struct {
	HTTPAddr      string
	PublicBaseURL string
	RedisAddr     string
	RedisPassword string
	RedisDB       int
	MeetingTTL    time.Duration
}

// Load reads configuration from environment variables with defaults.
func Load() (Config, error) {
	ttl, err := time.ParseDuration(getEnv("MEETING_TTL", "24h"))
	if err != nil {
		return Config{}, fmt.Errorf("parse MEETING_TTL: %w", err)
	}

	redisDB, err := strconv.Atoi(getEnv("REDIS_DB", "0"))
	if err != nil {
		return Config{}, fmt.Errorf("parse REDIS_DB: %w", err)
	}

	baseURL := strings.TrimRight(getEnv("PUBLIC_BASE_URL", "http://localhost:8080"), "/")

	return Config{
		HTTPAddr:      getEnv("HTTP_ADDR", ":8080"),
		PublicBaseURL: baseURL,
		RedisAddr:     getEnv("REDIS_ADDR", "localhost:6379"),
		RedisPassword: os.Getenv("REDIS_PASSWORD"),
		RedisDB:       redisDB,
		MeetingTTL:    ttl,
	}, nil
}

func getEnv(key, fallback string) string {
	if val, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(val)
	}
	return fallback
}
