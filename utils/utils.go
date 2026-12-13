package utils

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// SessionTTL is how long both the JWT and its backing DB session stay valid.
// Keep this in sync with the INTERVAL used by dbHelper.CreateUserSession.
const SessionTTL = 7 * 24 * time.Hour

// minSecretLength is the shortest HS256 key we accept. Anything shorter is
// brute-forceable offline once an attacker has a single token.
const minSecretLength = 32

var jwtSecret []byte

// InitJWT must be called once at startup, after the environment has been
// loaded. It used to be a package-level `var JwtSecret = []byte(os.Getenv(...))`,
// which ran before godotenv.Load() and therefore signed every token with an
// empty key.
func InitJWT(secret string) error {
	if len(secret) < minSecretLength {
		return fmt.Errorf(
			"JWT_SECRET must be at least %d characters, got %d",
			minSecretLength,
			len(secret),
		)
	}
	jwtSecret = []byte(secret)
	return nil
}

type JwtClaims struct {
	UserID    string `json:"user_id"`
	SessionID string `json:"session_id"`
	jwt.RegisteredClaims
}

func GenerateToken(UserID, SessionID string) (string, error) {
	if len(jwtSecret) == 0 {
		return "", errors.New("jwt secret not initialised")
	}

	now := time.Now()
	claims := JwtClaims{
		UserID:    UserID,
		SessionID: SessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(now.Add(SessionTTL)),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(jwtSecret)
}

func ValidateToken(tokenString string) (*JwtClaims, error) {
	if len(jwtSecret) == 0 {
		return nil, errors.New("jwt secret not initialised")
	}

	token, err := jwt.ParseWithClaims(
		tokenString,
		&JwtClaims{},
		func(*jwt.Token) (interface{}, error) { return jwtSecret, nil },
		// Pin the algorithm so a token claiming alg=none or alg=RS256 can
		// never be accepted against our HMAC key.
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(*JwtClaims)
	if !ok || !token.Valid {
		// Previously returned (nil, err) here with err == nil, so callers
		// checking `if err != nil` sailed past with nil claims and panicked.
		return nil, errors.New("invalid token claims")
	}
	if claims.UserID == "" || claims.SessionID == "" {
		return nil, errors.New("token missing required claims")
	}

	return claims, nil
}

func HashPassword(password string) (string, error) {
	hashedPassword, err := bcrypt.GenerateFromPassword(
		[]byte(password),
		bcrypt.DefaultCost,
	)
	return string(hashedPassword), err
}

func CheckPassword(hashedPassword, password string) bool {
	return bcrypt.CompareHashAndPassword(
		[]byte(hashedPassword),
		[]byte(password),
	) == nil
}
