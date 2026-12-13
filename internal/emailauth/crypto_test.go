package emailauth

import (
	"strings"
	"testing"
)

func TestNewPasswordLimits(t *testing.T) {
	for _, tc := range []struct {
		name, password string
		valid          bool
	}{
		{"five characters", "abcde", false},
		{"six letters", "abcdef", true},
		{"six digits", "012345", true},
		{"mixed", "abc!23", true},
		{"five multibyte characters", strings.Repeat("🏏", 5), false},
		{"six multibyte characters", strings.Repeat("🏏", 6), true},
		{"72 bytes", strings.Repeat("🏏", 18), true},
		{"73 bytes", strings.Repeat("🏏", 18) + "a", false},
		{"embedded null", "abc\x00def", false},
	} {
		if validNewPassword(tc.password) != tc.valid {
			t.Errorf("%s: expected validity %t", tc.name, tc.valid)
		}
	}
}

func TestEmailOTPRequiresSixDigits(t *testing.T) {
	if !otpPattern.MatchString("012345") {
		t.Error("six digits including a leading zero must be accepted")
	}
	for _, code := range []string{"12345", "1234567", "abcdef", "12345a"} {
		if otpPattern.MatchString(code) {
			t.Error("accepted a code other than six digits")
		}
	}
}
