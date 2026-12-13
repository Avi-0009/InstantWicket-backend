package emailauth

import (
	"encoding/base64"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Key         []byte
	Expiry      time.Duration
	Cooldown    time.Duration
	MaxAttempts int
}

func FromEnvironment() (Config, Mailer, error) {
	var cfg Config
	var err error
	cfg.Key, err = base64.StdEncoding.DecodeString(os.Getenv("OTP_HMAC_SECRET"))
	if err != nil || len(cfg.Key) < 32 || os.Getenv("OTP_HMAC_SECRET") == os.Getenv("JWT_SECRET") ||
		string(cfg.Key) == os.Getenv("JWT_SECRET") {
		return cfg, nil, errors.New("OTP_HMAC_SECRET requires independent base64-encoded random key material (at least 32 bytes)")
	}
	expiry, err := envInt("OTP_EXPIRY_MINUTES", 10, 2, 10)
	if err != nil {
		return cfg, nil, err
	}
	cooldown, err := envInt("OTP_RESEND_COOLDOWN_SECONDS", 60, 60, 120)
	if err != nil {
		return cfg, nil, err
	}
	cfg.MaxAttempts, err = envInt("OTP_MAX_ATTEMPTS", 5, 1, 5)
	if err != nil {
		return cfg, nil, err
	}
	cfg.Expiry, cfg.Cooldown = time.Duration(expiry)*time.Minute, time.Duration(cooldown)*time.Second
	if cfg.Cooldown >= cfg.Expiry {
		return cfg, nil, errors.New("OTP resend cooldown must be shorter than expiry")
	}
	mailer, err := NewBrevo(os.Getenv("BREVO_API_KEY"), os.Getenv("BREVO_SENDER_EMAIL"), os.Getenv("BREVO_SENDER_NAME"))
	return cfg, mailer, err
}

func envInt(name string, fallback, min, max int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, errors.New("invalid " + name)
	}
	return n, nil
}
