package emailauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Mailer interface {
	Send(context.Context, Mail) error
}

type Mail struct {
	Recipient string
	Purpose   string
	Code      string
	Minutes   int
}

type Brevo struct {
	endpoint string
	apiKey   string
	sender   address
	client   *http.Client
}

type address struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

type RetryAfter struct{ Delay time.Duration }

func (e RetryAfter) Error() string { return "transactional email provider rate-limited the request" }

func NewBrevo(key, sender, name string) (*Brevo, error) {
	if strings.TrimSpace(key) == "" || strings.ContainsAny(key, "\r\n") ||
		normalizeEmail(sender) == "" || strings.TrimSpace(name) == "" {
		return nil, errors.New("Brevo API key, verified sender email, and sender name are required")
	}
	return &Brevo{
		endpoint: "https://api.brevo.com/v3/smtp/email",
		apiKey:   key, sender: address{Email: normalizeEmail(sender), Name: strings.TrimSpace(name)},
		client: &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

func (b *Brevo) Send(ctx context.Context, message Mail) error {
	content, plaintext, data, err := renderMail(message)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(struct {
		Sender  address   `json:"sender"`
		To      []address `json:"to"`
		Subject string    `json:"subject"`
		HTML    string    `json:"htmlContent"`
		Text    string    `json:"textContent"`
	}{b.sender, []address{{Email: message.Recipient}}, data.Heading, content, plaintext})
	if err != nil {
		return errors.New("could not encode transactional email")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("could not prepare transactional email")
	}
	req.Header.Set("api-key", b.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	response, err := b.client.Do(req)
	if err != nil {
		return errors.New("transactional email provider could not confirm acceptance")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode == http.StatusTooManyRequests {
		delay := time.Minute
		if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 && seconds <= 3600 {
			delay = time.Duration(seconds) * time.Second
		} else if retryAt, err := http.ParseTime(response.Header.Get("Retry-After")); err == nil && time.Until(retryAt) > delay {
			delay = min(time.Until(retryAt), time.Hour)
		}
		return RetryAfter{Delay: delay}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("transactional email provider rejected the request (HTTP %d)", response.StatusCode)
	}
	return nil
}

type mailCopy struct {
	Heading, Message, Code, Safety string
	Minutes                        int
}

var brandedEmail = template.Must(template.New("instantwicket").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<body style="margin:0;background:#FAFAFA;color:#111111;font-family:Arial,sans-serif;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#FAFAFA;"><tr><td align="center" style="padding:24px 12px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="width:100%;max-width:550px;background:#FFFFFF;border:1px solid #e4e4e4;">
<tr><td style="background:#191919;color:#FFFF00;padding:18px 24px;font-weight:bold;font-size:20px;">InstantWicket</td></tr>
<tr><td style="padding:26px 24px;font-size:16px;line-height:1.5;">
<h1 style="font-size:26px;color:#111111;line-height:1.2;margin:0 0 14px;">{{.Heading}}</h1>
<p style="margin:0 0 16px;">{{.Message}}</p>
{{if .Code}}<p style="display:inline-block;background:#FFFF00;color:#111111;font-size:30px;letter-spacing:5px;font-weight:bold;padding:10px 14px;margin:0 0 16px;">{{.Code}}</p>
<p style="margin:0 0 16px;">This code expires in {{.Minutes}} minutes. Keep it to yourself.</p>{{end}}
<p style="margin:0 0 18px;">{{.Safety}}</p><p style="margin:0;">Team InstantWicket</p>
</td></tr></table></td></tr></table></body></html>`))

func renderMail(message Mail) (string, string, mailCopy, error) {
	data := mailCopy{Code: message.Code, Minutes: message.Minutes}
	switch message.Purpose {
	case registration:
		data.Heading = "You're almost in."
		data.Message = "Verify your email address to activate your cricket profile."
		data.Safety = "If you did not start registration, you can ignore this email."
	case enrollment:
		data.Heading = "Verify your InstantWicket email."
		data.Message = "Use this code to add your email to your existing cricket profile. Your matches and statistics stay with your account."
		data.Safety = "If you did not request this, ignore this email."
	case recovery:
		data.Heading = "Reset your password."
		data.Message = "Use this code to continue resetting your InstantWicket password."
		data.Safety = "If you did not request a reset, you can ignore this email."
	case "password_changed":
		data.Heading = "Your password was changed."
		data.Message = "Your InstantWicket password has been changed and your previous sessions have ended."
		data.Safety = "If you did not make this change, recover your account from InstantWicket."
		data.Code = ""
	default:
		return "", "", data, errors.New("unknown transactional email template")
	}
	var html bytes.Buffer
	if err := brandedEmail.Execute(&html, data); err != nil {
		return "", "", data, errors.New("could not render transactional email")
	}
	plain := data.Heading + "\n\n" + data.Message + "\n\n"
	if data.Code != "" {
		plain += fmt.Sprintf("%s\n\nThis code expires in %d minutes. Keep it to yourself.\n\n", data.Code, data.Minutes)
	}
	plain += data.Safety + "\n\nTeam InstantWicket\n"
	return html.String(), plain, data, nil
}
