package middleware

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// RateLimit is a small in-memory fixed-window limiter, enough to blunt
// password guessing and signup spam on a single-instance deployment. It is
// deliberately dependency-free; move to Redis if this ever runs multi-replica,
// since each replica keeps its own counters.
type RateLimit struct {
	mu      sync.Mutex
	hits    map[string]*window
	limit   int
	window  time.Duration
	lastGC  time.Time
	gcEvery time.Duration
}

type window struct {
	count     int
	expiresAt time.Time
}

func NewRateLimit(limit int, per time.Duration) *RateLimit {
	return &RateLimit{
		hits:    make(map[string]*window),
		limit:   limit,
		window:  per,
		lastGC:  time.Now(),
		gcEvery: per * 2,
	}
}

// Middleware counts every request against the limit. Use it where any traffic
// is worth throttling.
func (r *RateLimit) Middleware() gin.HandlerFunc {
	return r.middleware(false, clientIPKey)
}

// FailuresOnly counts a request against the limit only if the handler rejected
// it (4xx/5xx).
//
// Keying purely on request volume punishes the wrong people: a whole team
// signing up from one ground's shared WiFi looks identical to an attacker,
// because they all share a NAT'd IP. Charging only for failures means
// legitimate users are never throttled no matter how many of them there are,
// while someone guessing passwords burns their budget in seconds.
func (r *RateLimit) FailuresOnly() gin.HandlerFunc {
	return r.middleware(true, clientIPKey)
}

// FailuresByAccount charges failures to the account being targeted rather than
// the caller's IP.
//
// Behind a reverse proxy (Render, Vercel, nginx) every request arrives with the
// proxy's address unless TRUSTED_PROXIES is configured, so an IP-keyed limiter
// collapses the whole userbase into one bucket: ten wrong passwords from one
// attacker would lock out every user. Keying on the submitted phone number is
// proxy-independent and targets the actual threat, someone guessing their way
// into a specific account.
//
// Requests with no identifiable account fall back to the client IP.
func (r *RateLimit) FailuresByAccount() gin.HandlerFunc {
	return r.middleware(true, accountKey)
}

type keyFunc func(*gin.Context) string

func clientIPKey(c *gin.Context) string { return "ip:" + c.ClientIP() }

// accountKey reads phone_no out of the JSON body, restoring the body so the
// handler can still bind it.
func accountKey(c *gin.Context) string {
	var body struct {
		PhoneNo string `json:"phone_no"`
	}
	if err := bindAndRestore(c, &body); err == nil && body.PhoneNo != "" {
		return "acct:" + body.PhoneNo
	}
	return clientIPKey(c)
}

func (r *RateLimit) middleware(failuresOnly bool, key keyFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := key(c)

		if r.exceeded(key) {
			c.Header("Retry-After", strconv.Itoa(int(r.window.Seconds())))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "too many attempts, please wait a minute and try again",
			})
			return
		}

		if !failuresOnly {
			r.record(key)
			c.Next()
			return
		}

		c.Next()

		if c.Writer.Status() >= http.StatusBadRequest {
			r.record(key)
		}
	}
}

// exceeded reports whether key has already used up its budget, without
// consuming any of it.
func (r *RateLimit) exceeded(key string) bool {
	now := time.Now()

	r.mu.Lock()
	defer r.mu.Unlock()

	r.collect(now)

	entry, ok := r.hits[key]
	if !ok || now.After(entry.expiresAt) {
		return false
	}
	return entry.count >= r.limit
}

// record charges one unit against key's current window.
func (r *RateLimit) record(key string) {
	now := time.Now()

	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.hits[key]
	if !ok || now.After(entry.expiresAt) {
		r.hits[key] = &window{count: 1, expiresAt: now.Add(r.window)}
		return
	}
	entry.count++
}

// allow is the combined check-and-record used by the non-failure path and by
// tests.
func (r *RateLimit) allow(key string) bool {
	if r.exceeded(key) {
		return false
	}
	r.record(key)
	return true
}

// collect drops expired windows so the map cannot grow without bound as IPs
// churn. Called under the lock, at most once per gcEvery.
func (r *RateLimit) collect(now time.Time) {
	if now.Sub(r.lastGC) < r.gcEvery {
		return
	}
	for key, entry := range r.hits {
		if now.After(entry.expiresAt) {
			delete(r.hits, key)
		}
	}
	r.lastGC = now
}
