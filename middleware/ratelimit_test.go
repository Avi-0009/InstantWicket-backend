package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRateLimitAllowsUpToLimit(t *testing.T) {
	rl := NewRateLimit(3, time.Minute)

	for i := 1; i <= 3; i++ {
		if !rl.allow("1.2.3.4") {
			t.Fatalf("request %d blocked, want allowed", i)
		}
	}
	if rl.allow("1.2.3.4") {
		t.Fatal("request 4 allowed, want blocked")
	}
}

func TestRateLimitIsPerKey(t *testing.T) {
	rl := NewRateLimit(1, time.Minute)

	if !rl.allow("1.1.1.1") {
		t.Fatal("first caller blocked")
	}
	if !rl.allow("2.2.2.2") {
		t.Fatal("a different caller was blocked by the first caller's usage")
	}
}

func TestRateLimitWindowExpires(t *testing.T) {
	rl := NewRateLimit(1, 20*time.Millisecond)

	if !rl.allow("1.1.1.1") {
		t.Fatal("first request blocked")
	}
	if rl.allow("1.1.1.1") {
		t.Fatal("second request in window allowed")
	}

	time.Sleep(30 * time.Millisecond)

	if !rl.allow("1.1.1.1") {
		t.Fatal("request after window expiry still blocked")
	}
}

// The map must not grow forever as client IPs churn.
func TestRateLimitEvictsExpiredEntries(t *testing.T) {
	rl := NewRateLimit(5, 10*time.Millisecond)

	for i := 0; i < 50; i++ {
		rl.allow(string(rune('a' + i%26)))
	}
	time.Sleep(30 * time.Millisecond)

	// gcEvery is 2x the window, so this call triggers a collection.
	rl.allow("trigger")

	rl.mu.Lock()
	size := len(rl.hits)
	rl.mu.Unlock()

	if size > 1 {
		t.Fatalf("expected expired entries to be collected, %d remain", size)
	}
}

func TestRateLimitFailuresOnlyIgnoresSuccesses(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rl := NewRateLimit(2, time.Minute)
	r := gin.New()
	r.POST("/login", rl.FailuresOnly(), func(c *gin.Context) {
		if c.Query("ok") == "1" {
			c.JSON(http.StatusOK, gin.H{"ok": true})
			return
		}
		c.JSON(http.StatusUnauthorized, gin.H{"error": "bad credentials"})
	})

	call := func(path string) int {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.RemoteAddr = "10.0.0.1:1234"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	// Ten successful logins from one shared IP must never be throttled.
	for i := 0; i < 10; i++ {
		if got := call("/login?ok=1"); got != http.StatusOK {
			t.Fatalf("successful login %d returned %d, want 200", i+1, got)
		}
	}

	// Failures still burn the budget.
	if got := call("/login"); got != http.StatusUnauthorized {
		t.Fatalf("first failure returned %d, want 401", got)
	}
	if got := call("/login"); got != http.StatusUnauthorized {
		t.Fatalf("second failure returned %d, want 401", got)
	}
	if got := call("/login"); got != http.StatusTooManyRequests {
		t.Fatalf("third failure returned %d, want 429", got)
	}

	// And once throttled, even a valid password is refused for the window.
	if got := call("/login?ok=1"); got != http.StatusTooManyRequests {
		t.Fatalf("throttled success returned %d, want 429", got)
	}
}

// Behind a proxy every request shares one source IP, so the auth limiter must
// not let one attacker lock out unrelated accounts.
func TestFailuresByAccountIsolatesAccounts(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rl := NewRateLimit(2, time.Minute)
	r := gin.New()
	r.POST("/login", rl.FailuresByAccount(), func(c *gin.Context) {
		var body struct {
			PhoneNo  string `json:"phone_no"`
			Password string `json:"password"`
		}
		// Binding here also proves the body survived the limiter's peek.
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bad body"})
			return
		}
		if body.Password == "correct" {
			c.JSON(http.StatusOK, gin.H{"phone": body.PhoneNo})
			return
		}
		c.JSON(http.StatusUnauthorized, gin.H{"error": "bad credentials"})
	})

	// Every request comes from the same address, as it would behind Render.
	call := func(phone, password string) int {
		body := `{"phone_no":"` + phone + `","password":"` + password + `"}`
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "10.0.0.7:443"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	// Attacker burns the budget for one victim account.
	for i := 0; i < 2; i++ {
		if got := call("9000000001", "guess"); got != http.StatusUnauthorized {
			t.Fatalf("attempt %d returned %d, want 401", i+1, got)
		}
	}
	if got := call("9000000001", "guess"); got != http.StatusTooManyRequests {
		t.Fatalf("third attempt on target returned %d, want 429", got)
	}

	// A different account from the very same IP must be unaffected.
	if got := call("9000000002", "correct"); got != http.StatusOK {
		t.Fatalf("unrelated account returned %d, want 200 - one attacker locked out everyone", got)
	}
	if got := call("9000000002", "guess"); got != http.StatusUnauthorized {
		t.Fatalf("unrelated account failure returned %d, want 401", got)
	}
}

// The limiter peeks at the JSON body; the handler must still be able to read it.
func TestFailuresByAccountPreservesBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rl := NewRateLimit(5, time.Minute)
	r := gin.New()
	r.POST("/login", rl.FailuresByAccount(), func(c *gin.Context) {
		var body struct {
			PhoneNo  string `json:"phone_no"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			t.Errorf("handler could not read body after limiter: %v", err)
			c.Status(http.StatusBadRequest)
			return
		}
		if body.PhoneNo != "9000000003" || body.Password != "hunter2" {
			t.Errorf("handler saw %+v, body was altered", body)
		}
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/login",
		strings.NewReader(`{"phone_no":"9000000003","password":"hunter2"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", w.Code)
	}
}
