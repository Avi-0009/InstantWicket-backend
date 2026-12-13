package utils

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "test-secret-that-is-at-least-32-chars-long"

func TestInitJWTRejectsWeakSecrets(t *testing.T) {
	t.Cleanup(func() { jwtSecret = nil })

	for _, secret := range []string{"", "short", strings.Repeat("a", minSecretLength-1)} {
		if err := InitJWT(secret); err == nil {
			t.Fatalf("InitJWT(%q) = nil, want error", secret)
		}
	}

	if err := InitJWT(testSecret); err != nil {
		t.Fatalf("InitJWT(valid) = %v, want nil", err)
	}
}

// Guards the original bug: an uninitialised secret used to mean tokens were
// signed with an empty key, which anyone could reproduce.
func TestTokensRefusedWithoutSecret(t *testing.T) {
	t.Cleanup(func() { jwtSecret = nil })
	jwtSecret = nil

	if _, err := GenerateToken("user", "session"); err == nil {
		t.Fatal("GenerateToken with no secret = nil error, want error")
	}
	if _, err := ValidateToken("anything"); err == nil {
		t.Fatal("ValidateToken with no secret = nil error, want error")
	}
}

func TestGenerateAndValidateRoundTrip(t *testing.T) {
	t.Cleanup(func() { jwtSecret = nil })
	mustInit(t)

	token, err := GenerateToken("user-1", "session-1")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	claims, err := ValidateToken(token)
	if err != nil {
		t.Fatalf("ValidateToken: %v", err)
	}
	if claims.UserID != "user-1" || claims.SessionID != "session-1" {
		t.Fatalf("got %+v, want user-1/session-1", claims)
	}
}

func TestValidateTokenRejectsForeignSignature(t *testing.T) {
	t.Cleanup(func() { jwtSecret = nil })
	mustInit(t)

	forged := jwt.NewWithClaims(jwt.SigningMethodHS256, JwtClaims{
		UserID:    "attacker",
		SessionID: "session",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	signed, err := forged.SignedString([]byte("a-completely-different-32-char-key!!"))
	if err != nil {
		t.Fatalf("signing forged token: %v", err)
	}

	if _, err := ValidateToken(signed); err == nil {
		t.Fatal("ValidateToken accepted a token signed with another key")
	}
}

// An empty secret is exactly what the old package-level initialiser produced.
func TestValidateTokenRejectsEmptyKeySignature(t *testing.T) {
	t.Cleanup(func() { jwtSecret = nil })

	forged := jwt.NewWithClaims(jwt.SigningMethodHS256, JwtClaims{
		UserID:    "attacker",
		SessionID: "session",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	signed, err := forged.SignedString([]byte{})
	if err != nil {
		t.Fatalf("signing forged token: %v", err)
	}

	mustInit(t)
	if _, err := ValidateToken(signed); err == nil {
		t.Fatal("ValidateToken accepted an empty-key token")
	}
}

func TestValidateTokenRejectsExpired(t *testing.T) {
	t.Cleanup(func() { jwtSecret = nil })
	mustInit(t)

	expired := jwt.NewWithClaims(jwt.SigningMethodHS256, JwtClaims{
		UserID:    "user",
		SessionID: "session",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
		},
	})
	signed, err := expired.SignedString(jwtSecret)
	if err != nil {
		t.Fatalf("signing: %v", err)
	}

	if _, err := ValidateToken(signed); err == nil {
		t.Fatal("ValidateToken accepted an expired token")
	}
}

func TestValidateTokenRequiresExpiry(t *testing.T) {
	t.Cleanup(func() { jwtSecret = nil })
	mustInit(t)
	claims := JwtClaims{UserID: "user", SessionID: "session"}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(jwtSecret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateToken(signed); err == nil {
		t.Fatal("ValidateToken accepted a token with no expiry")
	}
}

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if hash == "correct horse battery" {
		t.Fatal("password stored in plaintext")
	}
	if !CheckPassword(hash, "correct horse battery") {
		t.Fatal("CheckPassword rejected the correct password")
	}
	if CheckPassword(hash, "wrong") {
		t.Fatal("CheckPassword accepted the wrong password")
	}
}

func mustInit(t *testing.T) {
	t.Helper()
	if err := InitJWT(testSecret); err != nil {
		t.Fatalf("InitJWT: %v", err)
	}
}
