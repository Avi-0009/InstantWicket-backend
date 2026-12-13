package config

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

func LoadConfig() {
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found. Falling back to system environment variables.")
	}
}

func GetEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}

// MustGetEnv returns the value of key or exits. Use it for anything the server
// cannot safely run without, so misconfiguration fails loudly at boot instead
// of silently degrading security at request time.
func MustGetEnv(key string) string {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		log.Fatalf("required environment variable %s is not set", key)
	}
	return value
}

func GetEnvBool(key string, fallback bool) bool {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		log.Printf("invalid boolean for %s, using %v", key, fallback)
		return fallback
	}
	return parsed
}

func ValidateRuntime() error {
	for _, key := range []string{"PORT", "DB_PORT"} {
		value := GetEnv(key, "")
		if value == "" && key == "PORT" {
			continue
		}
		port, err := strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("%s must be a valid TCP port", key)
		}
	}
	sslMode := GetEnv("DB_SSLMODE", "disable")
	switch sslMode {
	case "disable", "require", "verify-ca", "verify-full":
	default:
		return fmt.Errorf("DB_SSLMODE must be disable, require, verify-ca, or verify-full")
	}
	production := GetEnvBool("RENDER", false) || GetEnvBool("GIN_RELEASE", false)
	if production && sslMode == "disable" {
		return fmt.Errorf("DB_SSLMODE must require TLS in production")
	}
	origins := GetEnvList("CORS_ORIGINS", nil)
	if len(origins) == 0 {
		if production {
			return fmt.Errorf("CORS_ORIGINS must list approved HTTPS origins in production")
		}
		origins = []string{GetEnv("LOCAL_URL", "http://localhost:5173")}
		if origin := GetEnv("FRONTEND_URL", ""); origin != "" {
			origins = append(origins, origin)
		}
	}
	for _, origin := range origins {
		u, err := url.Parse(origin)
		if err != nil || strings.Contains(origin, "*") || u.Hostname() == "" || u.User != nil ||
			u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
			(u.Scheme != "https" && (production || u.Scheme != "http")) {
			return fmt.Errorf("CORS origins must be exact web origins without a path, query, or wildcard")
		}
	}
	return nil
}

// GetEnvList splits a comma-separated variable, trimming blanks. Used for
// CORS origins so additional deploy URLs need no code change.
func GetEnvList(key string, fallback []string) []string {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return fallback
	}

	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}
