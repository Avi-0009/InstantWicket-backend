package emailauth

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var confirmOwnedSmokeInbox = flag.Bool("iw-confirm-owned-brevo-inbox", false, "authorize two test messages to your own IW_BREVO_SMOKE_RECIPIENT")

func TestBrevoAuthorizedInboxSmoke(t *testing.T) {
	if !*confirmOwnedSmokeInbox {
		t.Skip("real Brevo delivery requires explicit authorization for a user-controlled inbox")
	}
	recipient := normalizeEmail(os.Getenv("IW_BREVO_SMOKE_RECIPIENT"))
	if recipient == "" {
		t.Fatal("set IW_BREVO_SMOKE_RECIPIENT to one authorized, user-controlled mailbox")
	}
	mailer, err := NewBrevo(os.Getenv("BREVO_API_KEY"), os.Getenv("BREVO_SENDER_EMAIL"), os.Getenv("BREVO_SENDER_NAME"))
	if err != nil {
		t.Fatal(err)
	}
	for _, purpose := range []string{registration, recovery} {
		code, err := mintOTP()
		if err != nil {
			t.Fatal("could not prepare a smoke code")
		}
		if err := mailer.Send(t.Context(), Mail{Recipient: recipient, Purpose: purpose, Code: code, Minutes: 10}); err != nil {
			t.Fatalf("Brevo did not accept the %s smoke message: %v", purpose, err)
		}
	}
	t.Log("Brevo accepted both branded messages. Confirm actual arrival in the authorized inbox.")
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBrevoRequestShapeAndProviderErrors(t *testing.T) {
	brevo, err := NewBrevo("transactional-test-key", "sender@example.invalid", "InstantWicket")
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{201, 429, 400, 500, 302} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			brevo.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://api.brevo.com/v3/smtp/email" || r.Method != "POST" ||
					r.Header.Get("api-key") != "transactional-test-key" || r.Header.Get("Content-Type") != "application/json" {
					t.Fatal("invalid Brevo request metadata")
				}
				var body struct {
					HTML string    `json:"htmlContent"`
					Text string    `json:"textContent"`
					To   []address `json:"to"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.To) != 1 ||
					!strings.Contains(body.HTML, "000019") || !strings.Contains(body.Text, "000019") ||
					strings.Contains(body.HTML, "transactional-test-key") || strings.Contains(body.HTML, "<img") {
					t.Fatal("invalid transactional email payload")
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": []string{"90"}},
					Body: io.NopCloser(strings.NewReader("raw-provider-error-private-data")), Request: r}, nil
			})
			err := brevo.Send(context.Background(), Mail{"recipient@example.invalid", registration, "000019", 10})
			if (err == nil) != (status == 201) {
				t.Fatal("unexpected provider acceptance result")
			}
			if err != nil && (strings.Contains(err.Error(), "raw-provider") || strings.Contains(err.Error(), "000019")) {
				t.Fatal("provider error leaked sensitive data")
			}
			var throttled RetryAfter
			if status == 429 && (!errors.As(err, &throttled) || throttled.Delay != 90*time.Second) {
				t.Fatal("429 did not preserve the provider cooldown")
			}
		})
	}
}

func TestBrevoHonorsTimeoutWithoutRetry(t *testing.T) {
	brevo, err := NewBrevo("transactional-test-key", "sender@example.invalid", "InstantWicket")
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	brevo.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		attempts++
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := brevo.Send(ctx, Mail{"recipient@example.invalid", recovery, "121212", 10}); err == nil || attempts != 1 {
		t.Fatal("timeout must be unconfirmed and must not retry")
	}
}

func TestBrandedTemplatesAndOTPBinding(t *testing.T) {
	for _, purpose := range []string{registration, enrollment, recovery, "password_changed"} {
		html, text, _, err := renderMail(Mail{"recipient@example.invalid", purpose, "<script>alert(1)</script>", 10})
		if err != nil || !strings.Contains(html, "#FFFF00") || strings.Contains(html, "<script>") ||
			!strings.Contains(text, "Team InstantWicket") {
			t.Fatal("template escapes user content and includes branding")
		}
		if purpose == "password_changed" && strings.Contains(text, "alert(1)") {
			t.Fatal("notification included a code")
		}
	}
	s := Service{cfg: Config{Key: make([]byte, 32)}}
	c := challenge{ID: "one", Purpose: registration, Recipient: "a@example.invalid", Scope: []byte{1}}
	digest := s.otpDigest(c, "111111")
	other := c
	other.Purpose = recovery
	if string(digest) == string(s.otpDigest(other, "111111")) {
		t.Fatal("OTP reused across contexts")
	}
	other = c
	other.Recipient = "b@example.invalid"
	if string(digest) == string(s.otpDigest(other, "111111")) {
		t.Fatal("OTP reused across recipients")
	}
	for range 25 {
		code, err := mintOTP()
		if err != nil || !otpPattern.MatchString(code) {
			t.Fatal("invalid OTP generation")
		}
	}
}
