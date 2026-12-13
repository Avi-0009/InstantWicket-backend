package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func request(method, path, body, token string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func TestPasswordRecoveryUnavailable(t *testing.T) {
	router := NewServer()
	for _, input := range []struct{ name, body, token string }{
		{"empty", "", ""},
		{"invalid_json", "{", ""},
		{"synthetic_account", `{"phone_no":"9000000001","password":"synthetic-test-password"}`, ""},
		{"invalid_token", "{}", "invalid-test-token"},
	} {
		t.Run(input.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request(http.MethodPut, "/v1/auth/reset-password", input.body, input.token))
			if w.Code != http.StatusServiceUnavailable || w.Header().Get("Cache-Control") != "no-store" ||
				w.Body.String() != `{"error":"Password recovery is temporarily unavailable."}` {
				t.Fatalf("unexpected recovery response: HTTP %d", w.Code)
			}
		})
	}
}

func TestListingRejectsInvalidInputs(t *testing.T) {
	router := NewServer()
	for _, path := range []string{
		"/v1/matches?status=live", "/v1/matches?page=0", "/v1/matches?limit=51",
		"/v1/matches?page=99999999999999999999", "/v1/matches?page=10001", "/v1/matches?limit=",
		"/v1/player_stats/not-a-uuid/matches",
		"/v1/player_stats/00000000-0000-0000-0000-000000000001/matches?limit=101",
	} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request(http.MethodGet, path, "", ""))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("want HTTP 400, got %d", w.Code)
			}
		})
	}
}

func TestLivenessAndUnreadyWithoutDatabase(t *testing.T) {
	router := NewServer()
	for path, want := range map[string]int{"/v1/ping": http.StatusOK, "/v1/health": http.StatusServiceUnavailable} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request(http.MethodGet, path, "", ""))
		if w.Code != want {
			t.Fatalf("GET %s: got %d, want %d", path, w.Code, want)
		}
	}
}

func TestBearerCORSAllowlist(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "https://instant-wicket-stryker.vercel.app")
	router := NewServer()
	for _, test := range []struct {
		origin string
		status int
	}{
		{"https://instant-wicket-stryker.vercel.app", http.StatusNoContent},
		{"https://unrelated.vercel.app", http.StatusForbidden},
	} {
		r := request(http.MethodOptions, "/v1/matches", "", "")
		r.Header.Set("Origin", test.origin)
		r.Header.Set("Access-Control-Request-Method", "GET")
		r.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != test.status || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("unexpected preflight response for %s: HTTP %d", test.origin, w.Code)
		}
		if test.status == http.StatusNoContent && (w.Header().Get("Access-Control-Allow-Origin") != test.origin ||
			!strings.Contains(strings.ToLower(w.Header().Get("Access-Control-Allow-Headers")), "authorization")) {
			t.Fatal("approved preflight omitted origin or Authorization")
		}
	}
}
