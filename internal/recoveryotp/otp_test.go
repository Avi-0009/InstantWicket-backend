package recoveryotp

import (
	"errors"
	"regexp"
	"testing"
	"time"
)

func TestChallengeLifecycle(t *testing.T) {
	key := [32]byte{1, 2, 3}
	now := time.Unix(1000, 0)
	account := "synthetic-account"
	type testMail struct{ recipient, code string }
	var mailbox []testMail
	send := func(recipient, code string) { mailbox = append(mailbox, testMail{recipient, code}) }
	challenge, code, err := Issue(key, account, RecoverPassword, now, nil)
	if err != nil || !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
		t.Fatal("expected a six-digit challenge")
	}
	send("synthetic@example.invalid", code)
	if _, _, err := Issue(key, account, RecoverPassword, now, &challenge); !errors.Is(err, ErrCooldown) {
		t.Fatal("resend passed during cooldown")
	}
	if err := challenge.Verify(key, "other-account", RecoverPassword, mailbox[0].code, now); !errors.Is(err, ErrInvalid) {
		t.Fatal("challenge crossed accounts")
	}
	if err := challenge.Verify(key, account, VerifyEmail, code, now); !errors.Is(err, ErrInvalid) {
		t.Fatal("challenge crossed purposes")
	}
	if err := challenge.Verify(key, account, RecoverPassword, mailbox[0].code, now); err != nil {
		t.Fatal("known challenge was rejected")
	}
	if err := challenge.Verify(key, account, RecoverPassword, code, now); !errors.Is(err, ErrInvalid) {
		t.Fatal("challenge could be reused")
	}
}

func TestAttemptAndExpiryLimits(t *testing.T) {
	key := [32]byte{1}
	now := time.Unix(1000, 0)
	challenge, code, err := Issue(key, "synthetic", VerifyEmail, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	expiring := challenge
	for range MaxAttempts {
		if err := challenge.Verify(key, "synthetic", VerifyEmail, "wrong!", now); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid code was accepted")
		}
	}
	if challenge.Attempts != MaxAttempts || challenge.Verify(key, "synthetic", VerifyEmail, code, now) == nil {
		t.Fatal("attempt limit was bypassed")
	}
	if expiring.Verify(key, "synthetic", VerifyEmail, code, now.Add(Lifetime)) == nil {
		t.Fatal("expired code was accepted")
	}
}
