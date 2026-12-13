package emailauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/mail"
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	registration = "registration"
	enrollment   = "enrollment"
	recovery     = "recovery"
)

var digits = regexp.MustCompile(`^[1-9][0-9]{9}$`)
var legacyDigits = regexp.MustCompile(`^[0-9]{10}$`)
var otpPattern = regexp.MustCompile(`^[0-9]{6}$`)
var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func normalizeEmail(input string) string {
	value := strings.ToLower(strings.TrimSpace(input))
	to, err := mail.ParseAddress(value)
	if err != nil || len(value) > 254 || to.Name != "" || to.Address != value {
		return ""
	}
	i := strings.LastIndexByte(value, '@')
	if i <= 0 || !strings.Contains(value[i+1:], ".") {
		return ""
	}
	return value
}

func normalizePhone(x string) string {
	x = strings.TrimSpace(x)
	if digits.MatchString(x) {
		return x
	}
	return ""
}

func validNewPassword(password string) bool {
	return len(password) <= 72 && utf8.RuneCountInString(password) >= 12 && strings.IndexByte(password, 0) < 0
}

func requesterBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "unknown"
	}
	addr = addr.Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

func secret() (string, []byte, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(value[:])
	hash := sha256.Sum256(value[:])
	return token, hash[:], nil
}

func tokenHash(token string) []byte {
	if len(token) != 43 {
		return nil
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(b) != 32 {
		return nil
	}
	digest := sha256.Sum256(b)
	return digest[:]
}

func randomID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}

func mintOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func keyed(key []byte, domain string, values ...string) []byte {
	h := hmac.New(sha256.New, key)
	fmt.Fprintf(h, "%q", domain)
	for _, value := range values {
		fmt.Fprintf(h, ":%q", value)
	}
	return h.Sum(nil)
}
