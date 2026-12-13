// Package recoveryotp implements the recovery challenge rules. The caller
// must persist each transition atomically with a row lock before replying.
package recoveryotp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"
)

type Purpose string

const (
	VerifyEmail     Purpose = "verify_email"
	RecoverPassword Purpose = "recover_password"

	Lifetime       = 10 * time.Minute
	ResendCooldown = time.Minute
	MaxAttempts    = 5
)

var (
	ErrCooldown = errors.New("challenge resend cooldown")
	ErrInvalid  = errors.New("challenge is invalid or unavailable")
)

type Challenge struct {
	ID        string
	AccountID string
	Purpose   Purpose
	Digest    [sha256.Size]byte
	ExpiresAt time.Time
	ResendAt  time.Time
	Attempts  int
	Consumed  bool
}

// Issue replaces the previous challenge for an account and purpose. Persist
// the new challenge before delivering the returned code to its bound address.
func Issue(key [32]byte, accountID string, purpose Purpose, now time.Time, previous *Challenge) (Challenge, string, error) {
	if key == [32]byte{} || accountID == "" || (purpose != VerifyEmail && purpose != RecoverPassword) {
		return Challenge{}, "", ErrInvalid
	}
	if previous != nil {
		if previous.AccountID != accountID || previous.Purpose != purpose {
			return Challenge{}, "", ErrInvalid
		}
		if now.Before(previous.ResendAt) {
			return Challenge{}, "", ErrCooldown
		}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Challenge{}, "", err
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return Challenge{}, "", err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	challenge := Challenge{
		ID: hex.EncodeToString(id[:]), AccountID: accountID, Purpose: purpose,
		ExpiresAt: now.Add(Lifetime), ResendAt: now.Add(ResendCooldown),
	}
	challenge.Digest = digest(key, challenge, code)
	return challenge, code, nil
}

// Verify records an attempt. Persist failures as well as success. For recovery,
// consume the challenge in the same transaction as the authorized mutation.
func (c *Challenge) Verify(key [32]byte, accountID string, purpose Purpose, code string, now time.Time) error {
	if key == [32]byte{} || c.ID == "" || c.AccountID != accountID || c.Purpose != purpose ||
		c.Consumed || c.Attempts >= MaxAttempts || !now.Before(c.ExpiresAt) {
		return ErrInvalid
	}
	c.Attempts++
	if len(code) != 6 {
		return ErrInvalid
	}
	sum := digest(key, *c, code)
	if !hmac.Equal(sum[:], c.Digest[:]) {
		return ErrInvalid
	}
	c.Consumed = true
	return nil
}

func digest(key [32]byte, challenge Challenge, code string) [sha256.Size]byte {
	mac := hmac.New(sha256.New, key[:])
	fmt.Fprintf(mac, "instantwicket-otp/v1:%q:%q:%q:%q", challenge.ID, challenge.AccountID, challenge.Purpose, code)
	var sum [sha256.Size]byte
	copy(sum[:], mac.Sum(nil))
	return sum
}
