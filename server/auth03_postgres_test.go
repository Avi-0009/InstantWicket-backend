package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/internal/emailauth"
	"github.com/Avi-0009/InstantWicket-backend/utils"
	"github.com/gin-gonic/gin"
	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

func isolatedAuthDB(t *testing.T) (*sqlx.DB, *migrate.Migrate) {
	t.Helper()
	dsn := os.Getenv("IW_AUTH_TEST_DSN")
	if dsn == "" {
		t.Skip("IW_AUTH_TEST_DSN is unset")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid disposable database configuration")
	}
	if (cfg.Host != "127.0.0.1" && cfg.Host != "::1") || cfg.Port != 55433 || len(cfg.Fallbacks) != 0 ||
		(cfg.Database != "instantwicket_auth_test" && cfg.Database != "instantwicket_test_release") {
		t.Fatal("authentication tests require a disposable loopback PostgreSQL database")
	}
	admin := sqlx.NewDb(stdlib.OpenDB(*cfg), "pgx")
	t.Cleanup(func() { _ = admin.Close() })
	schema := "auth03_" + strings.ReplaceAll(time.Now().UTC().Format("20060102150405.000000000"), ".", "_")
	quoted := pgx.Identifier{schema}.Sanitize()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal("could not create disposable test schema")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(ctx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error("could not drop disposable test schema")
		}
	})
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["search_path"] = quoted
	db := sqlx.NewDb(stdlib.OpenDB(*cfg), "pgx")
	t.Cleanup(func() { _ = db.Close() })
	driver, err := postgres.WithInstance(db.DB, &postgres.Config{SchemaName: schema})
	if err != nil {
		t.Fatal("could not initialize test migrations")
	}
	m, err := migrate.NewWithDatabaseInstance("file://../database/migrations", "postgres", driver)
	if err != nil {
		t.Fatal("could not read test migrations")
	}
	t.Cleanup(func() { _, _ = m.Close() })
	return db, m
}

func TestAUTH03CleanInstallation(t *testing.T) {
	db, migration := isolatedAuthDB(t)
	if err := migration.Up(); err != nil {
		t.Fatalf("clean migrations: %v", err)
	}
	version, dirty, err := migration.Version()
	if err != nil || version != 13 || dirty {
		t.Fatalf("expected clean version 13, got %d", version)
	}
	active, err := emailauth.Enforced(context.Background(), db)
	if err != nil || active {
		t.Fatal("schema migration enabled authentication by itself")
	}
}

type fakeMail chan emailauth.Mail

func (f fakeMail) Send(ctx context.Context, message emailauth.Mail) error {
	select {
	case f <- message:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f fakeMail) receive(t *testing.T, purpose string) emailauth.Mail {
	t.Helper()
	select {
	case message := <-f:
		if message.Purpose != purpose {
			t.Fatal("wrong transactional template received")
		}
		return message
	case <-time.After(3 * time.Second):
		t.Fatal("fake provider did not receive expected message")
	}
	return emailauth.Mail{}
}

type authReply struct {
	status int
	raw    []byte
	cache  string
	fields map[string]any
}

func authCall(router *gin.Engine, method, path, token string, payload any) authReply {
	body, _ := json.Marshal(payload)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request(method, "/v1/auth"+path, string(body), token))
	var values map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &values)
	return authReply{recorder.Code, recorder.Body.Bytes(), recorder.Header().Get("Cache-Control"), values}
}

func TestAUTH03DisabledKeepsLegacyRecoveryContained(t *testing.T) {
	router := NewServer()
	capability := authCall(router, "GET", "/config", "", nil)
	expectAuth(t, capability, 200)
	if active, ok := capability.fields["email_auth"].(bool); !ok || active {
		t.Fatal("verified email registration unexpectedly available")
	}
	expectAuth(t, authCall(router, "PUT", "/reset-password", "", map[string]string{}), 503)
	if authCall(router, "POST", "/recovery/request", "", map[string]string{}).status != 404 {
		t.Fatal("replacement recovery active without explicit configuration")
	}
}

func expectAuth(t *testing.T, r authReply, want int) {
	t.Helper()
	if r.status != want || r.cache != "no-store" {
		t.Fatalf("expected HTTP %d with no-store, got HTTP %d", want, r.status)
	}
}

func codeRequest(r authReply, purpose, code string) map[string]any {
	return map[string]any{"challenge_id": r.fields["challenge_id"], "challenge_token": r.fields["challenge_token"],
		"purpose": purpose, "code": code}
}

func tokenIn(t *testing.T, r authReply) string {
	t.Helper()
	obj, ok := r.fields["session"].(map[string]any)
	if !ok {
		t.Fatal("authenticated session missing")
	}
	token, _ := obj["token"].(string)
	if token == "" {
		t.Fatal("authenticated token missing")
	}
	return token
}

func TestAUTH03PostgreSQLFlows(t *testing.T) {
	db, m := isolatedAuthDB(t)
	if err := m.Migrate(9); err != nil {
		t.Fatalf("legacy migration setup: %v", err)
	}
	const cred = "Synthetic-local-password!"
	const newCred = "Synthetic-new-password!"
	hash, err := utils.HashPassword(cred)
	if err != nil {
		t.Fatal(err)
	}
	var user, player, teamA, teamB, match, oldSession string
	mustGet := func(t *testing.T, out *string, query string, args ...any) {
		t.Helper()
		if err := db.Get(out, query, args...); err != nil {
			t.Fatalf("fixture write: %v", err)
		}
	}
	mustGet(t, &user, "INSERT INTO users(name,phone_no,password) VALUES ('Legacy Player','9000000011',$1) RETURNING id", hash)
	mustGet(t, &player, "INSERT INTO player_stats(user_id,career_runs,batting_style,bowling_style) VALUES ($1,37,'Right Handed','Right Arm Fast') RETURNING id", user)
	mustGet(t, &teamA, "INSERT INTO teams(name,created_by) VALUES ('Synthetic A',$1) RETURNING id", user)
	mustGet(t, &teamB, "INSERT INTO teams(name,created_by) VALUES ('Synthetic B',$1) RETURNING id", user)
	mustGet(t, &match, "INSERT INTO matches(team_a_id,team_b_id,created_by,overs_limit,status) VALUES ($1,$2,$3,2,'completed') RETURNING id", teamA, teamB, user)
	if _, err := db.Exec("INSERT INTO player_match_stats(match_id,team_id,player_id,runs_scored) VALUES ($1,$2,$3,37)", match, teamA, player); err != nil {
		t.Fatal(err)
	}
	mustGet(t, &oldSession, "INSERT INTO user_sessions(user_id,expires_at) VALUES ($1,now()+interval '1 hour') RETURNING id", user)
	if err := m.Up(); err != nil {
		t.Fatalf("migration 9 to 13: %v", err)
	}
	if err := utils.InitJWT("synthetic-test-signing-key-long-enough"); err != nil {
		t.Fatal(err)
	}
	oldToken, err := utils.GenerateToken(user, oldSession)
	if err != nil {
		t.Fatal(err)
	}
	oldDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = oldDB })
	t.Run("staged_auth_preserves_legacy_sessions_and_analytics", func(t *testing.T) {
		if err := emailauth.ConfigurePolicy(context.Background(), db, false); err != nil {
			t.Fatal(err)
		}
		staged := NewRuntimeServer(nil)
		config := authCall(staged, http.MethodGet, "/config", "", nil)
		expectAuth(t, config, http.StatusOK)
		if config.fields["email_auth"] != false {
			t.Fatal("staged runtime enabled email enforcement")
		}
		expectAuth(t, authCall(staged, http.MethodPost, "/login", "", map[string]string{
			"phone_no": "9000000011", "password": cred,
		}), http.StatusOK)
		expectAuth(t, authCall(staged, http.MethodPut, "/reset-password", "", nil), http.StatusServiceUnavailable)

		for _, route := range []struct{ method, path, token string }{
			{http.MethodGet, "/v1/player_stats/" + player + "/matches", ""},
			{http.MethodGet, "/v1/scoring/analytics/" + match, ""},
			{http.MethodPost, "/v1/scoring/match/" + match + "/complete", oldToken},
		} {
			recorder := httptest.NewRecorder()
			staged.ServeHTTP(recorder, request(route.method, route.path, "", route.token))
			if recorder.Code != http.StatusOK {
				t.Errorf("staged %s route returned HTTP %d", route.method, recorder.Code)
			}
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := emailauth.Config{Key: bytes.Repeat([]byte{21}, 32), Expiry: 10 * time.Minute, Cooldown: time.Minute, MaxAttempts: 5}
	fake := make(fakeMail, 20)
	service, err := emailauth.New(ctx, db, cfg, fake)
	if err != nil {
		t.Fatal(err)
	}
	if err := emailauth.ConfigurePolicy(ctx, db, true); err != nil {
		t.Fatal(err)
	}
	if err := emailauth.ConfigurePolicy(ctx, db, false); err == nil {
		t.Fatal("enforcement reopened legacy auth")
	}
	router := NewRuntimeServer(service)
	post := func(path string, payload any) authReply { return authCall(router, http.MethodPost, path, "", payload) }

	t.Run("unknown_login_is_generic_and_consumes_rate_budget", func(t *testing.T) {
		var before, after int
		const totalHits = "SELECT COALESCE(SUM(hits), 0) FROM auth_rate_limits"
		if err := db.Get(&before, totalHits); err != nil {
			t.Fatal("could not read login rate budgets")
		}
		for _, identifier := range []string{"absent-login@example.invalid", "9000000099"} {
			reply := post("/login", map[string]string{"identifier": identifier, "password": cred})
			expectAuth(t, reply, http.StatusUnauthorized)
			if reply.fields["error"] != "Invalid credentials or too many attempts." {
				t.Fatal("unknown login did not use the generic credential response")
			}
		}
		// Each miss must commit both the requester and identifier budget.
		if err := db.Get(&after, totalHits); err != nil || after-before != 4 {
			t.Fatalf("unknown login committed %d rate hits, want 4", after-before)
		}
	})

	t.Run("legacy_password_cannot_claim_identity_and_existing_records_are_preserved", func(t *testing.T) {
		expectAuth(t, authCall(router, "GET", "/profile", oldToken, nil), 401)
		expectAuth(t, authCall(NewRuntimeServer(nil), "POST", "/login", "", map[string]string{"phone_no": "9000000011", "password": cred}), 503)
		unverified := post("/recovery/request", map[string]string{"email": "unverified@example.invalid"})
		expectAuth(t, unverified, 202)
		var recoveryCount int
		if err := db.Get(&recoveryCount, "SELECT count(*) FROM auth_challenges WHERE purpose='recovery'"); err != nil || recoveryCount != 0 {
			t.Fatal("recovery was issued to an unverified target")
		}
		login := post("/login", map[string]string{"identifier": "9000000011", "password": cred})
		expectAuth(t, login, 401)
		if login.fields["enrollment_token"] != nil || login.fields["token"] != nil {
			t.Fatal("password-only legacy account received an ownership capability")
		}
		if post("/enrollment/start", map[string]string{"email": "legacy@example.invalid"}).status != http.StatusNotFound {
			t.Fatal("password-only enrollment route is active")
		}
		expectAuth(t, post("/challenges/verify", map[string]string{"purpose": "enrollment"}), http.StatusBadRequest)
		var enrolled int
		if err := db.Get(&enrolled, "SELECT count(*) FROM auth_enrollments"); err != nil || enrolled != 0 {
			t.Fatal("password-only request created an enrollment")
		}
		// The fixture models an independently reviewed identity. There is no HTTP
		// route that grants verification for an old password.
		if _, err := db.Exec("UPDATE users SET email='legacy@example.invalid', email_verified_at=now(), auth_version=auth_version+1 WHERE id=$1", user); err != nil {
			t.Fatal("could not prepare approved recovery fixture")
		}
		confirmed := post("/login", map[string]string{"identifier": "LEGACY@example.invalid", "password": cred})
		expectAuth(t, confirmed, http.StatusOK)
		session, _ := confirmed.fields["token"].(string)
		me := authCall(router, "GET", "/profile", session, nil)
		expectAuth(t, me, 200)
		account := me.fields["user"].(map[string]any)
		if account["id"] != user || account["email"] != "legacy@example.invalid" {
			t.Fatal("legacy identity was replaced")
		}
		expectAuth(t, authCall(router, "GET", "/profile", oldToken, nil), 401)
		var kept int
		err := db.Get(&kept, `SELECT count(*) FROM player_stats ps JOIN player_match_stats pms ON ps.id=pms.player_id
			WHERE ps.id=$1 AND ps.user_id=$2 AND pms.match_id=$3 AND ps.career_runs=37 AND pms.runs_scored=37`, player, user, match)
		if err != nil || kept != 1 {
			t.Fatal("legacy cricket records changed")
		}
		public := httptest.NewRecorder()
		router.ServeHTTP(public, request("GET", "/v1/player_stats/"+player, "", ""))
		if public.Code != 200 || bytes.Contains(public.Body.Bytes(), []byte("legacy@example.invalid")) || bytes.Contains(public.Body.Bytes(), []byte("9000000011")) {
			t.Fatal("public profile leaked private account data")
		}
	})

	t.Run("registration_concurrency_resend_and_replay", func(t *testing.T) {
		payload := map[string]string{"name": "Synthetic Register", "phone_no": "9000000012", "email": "registration@example.invalid", "password": cred}
		initial := post("/register", payload)
		expectAuth(t, initial, 202)
		first := fake.receive(t, "registration")
		expectAuth(t, post("/challenges/resend", codeRequest(initial, "registration", "")), 429)
		expectAuth(t, post("/login", map[string]string{"identifier": "9000000012", "password": cred}), 401)
		if _, err := db.Exec("UPDATE auth_rate_limits SET window_until=now()-interval '1 second'; UPDATE auth_challenges SET resend_at=created_at+interval '1 microsecond'"); err != nil {
			t.Fatal(err)
		}
		replacement := post("/challenges/resend", codeRequest(initial, "registration", ""))
		expectAuth(t, replacement, 202)
		second := fake.receive(t, "registration")
		expectAuth(t, post("/challenges/verify", codeRequest(initial, "registration", first.Code)), 400)
		expectAuth(t, post("/challenges/verify", codeRequest(replacement, "recovery", second.Code)), 400)
		// Open a second pending registration for the same details without
		// deleting the first. Uniqueness is enforced at promotion.
		if _, err := db.Exec("UPDATE auth_rate_limits SET window_until=now()-interval '1 second'"); err != nil {
			t.Fatal(err)
		}
		competing := post("/register", payload)
		expectAuth(t, competing, 202)
		third := fake.receive(t, "registration")
		cross := codeRequest(replacement, "registration", second.Code)
		cross["challenge_token"] = competing.fields["challenge_token"]
		expectAuth(t, post("/challenges/verify", cross), 400)
		var group sync.WaitGroup
		two := [2]authReply{}
		group.Go(func() { two[0] = post("/challenges/verify", codeRequest(replacement, "registration", second.Code)) })
		group.Go(func() { two[1] = post("/challenges/verify", codeRequest(competing, "registration", third.Code)) })
		group.Wait()
		if min(two[0].status, two[1].status) != 200 || max(two[0].status, two[1].status) != 400 {
			t.Fatal("concurrent registrations did not resolve to one account")
		}
		expectAuth(t, post("/challenges/verify", codeRequest(replacement, "registration", second.Code)), 400)
		var users, players int
		_ = db.Get(&users, "SELECT count(*) FROM users WHERE email='registration@example.invalid'")
		_ = db.Get(&players, "SELECT count(*) FROM player_stats ps JOIN users u ON u.id=ps.user_id WHERE u.email='registration@example.invalid'")
		if users != 1 || players != 1 {
			t.Fatal("permanent registration duplicated identity")
		}
		expectAuth(t, post("/login", map[string]string{"identifier": "REGISTRATION@example.invalid", "password": cred}), 200)
		expectAuth(t, post("/login", map[string]string{"identifier": "9000000012", "password": cred}), 200)
	})

	t.Run("attempts_persist_and_expired_codes_fail", func(t *testing.T) {
		start := post("/register", map[string]string{"name": "Synthetic Attempts", "phone_no": "9000000013", "email": "attempts@example.invalid", "password": cred})
		expectAuth(t, start, 202)
		code := fake.receive(t, "registration")
		wrong := "111111"
		if wrong == code.Code {
			wrong = "222222"
		}
		for range 5 {
			expectAuth(t, post("/challenges/verify", codeRequest(start, "registration", wrong)), 400)
		}
		restart, err := emailauth.New(ctx, db, cfg, fake)
		if err != nil {
			t.Fatal(err)
		}
		expectAuth(t, authCall(NewRuntimeServer(restart), "POST", "/challenges/verify", "", codeRequest(start, "registration", code.Code)), 400)
		var attempts int
		if err := db.Get(&attempts, "SELECT failed_attempts FROM auth_challenges WHERE id=$1", start.fields["challenge_id"]); err != nil || attempts != 5 {
			t.Fatal("attempt count was not persisted")
		}
		expiring := post("/register", map[string]string{"name": "Synthetic Expired", "phone_no": "9000000014", "email": "expired@example.invalid", "password": cred})
		expectAuth(t, expiring, 202)
		expired := fake.receive(t, "registration")
		if _, err := db.Exec("UPDATE auth_challenges SET created_at=now()-interval '11 minutes', resend_at=now()-interval '10 minutes', expires_at=now()-interval '1 minute' WHERE id=$1", expiring.fields["challenge_id"]); err != nil {
			t.Fatal(err)
		}
		expectAuth(t, post("/challenges/verify", codeRequest(expiring, "registration", expired.Code)), 400)
	})

	t.Run("recovery_is_uniform_and_grant_and_sessions_are_single_use", func(t *testing.T) {
		old := post("/login", map[string]string{"identifier": "legacy@example.invalid", "password": cred})
		expectAuth(t, old, 200)
		token, _ := old.fields["token"].(string)
		unknown := post("/recovery/request", map[string]string{"email": "unknown@example.invalid"})
		known := post("/recovery/request", map[string]string{"email": "legacy@example.invalid"})
		expectAuth(t, unknown, 202)
		expectAuth(t, known, 202)
		if unknown.fields["message"] != known.fields["message"] || len(unknown.raw) != len(known.raw) {
			t.Fatal("recovery response enumerates accounts")
		}
		code := fake.receive(t, "recovery")
		if bytes.Contains(known.raw, []byte(strconv.Quote(code.Code))) {
			t.Fatal("OTP leaked in recovery response")
		}
		expectAuth(t, post("/challenges/verify", codeRequest(unknown, "recovery", code.Code)), 400)
		var group sync.WaitGroup
		two := [2]authReply{}
		for i := range two {
			group.Go(func() { two[i] = post("/challenges/verify", codeRequest(known, "recovery", code.Code)) })
		}
		group.Wait()
		if min(two[0].status, two[1].status) != 200 || max(two[0].status, two[1].status) != 400 {
			t.Fatal("concurrent OTP verification did not produce exactly one grant")
		}
		result := two[0]
		if result.status != 200 {
			result = two[1]
		}
		grant, _ := result.fields["reset_grant"].(string)
		if grant == "" || result.fields["session"] != nil {
			t.Fatal("reset grant has invalid scope")
		}
		expectAuth(t, authCall(router, "GET", "/profile", grant, nil), 401)
		payload := map[string]string{"reset_grant": grant, "password": newCred}
		expectAuth(t, post("/recovery/complete", payload), 200)
		expectAuth(t, post("/recovery/complete", payload), 400)
		notice := fake.receive(t, "password_changed")
		if notice.Code != "" {
			t.Fatal("password change notification contained a code")
		}
		expectAuth(t, authCall(router, "GET", "/profile", token, nil), 401)
		expectAuth(t, post("/login", map[string]string{"identifier": "9000000011", "password": cred}), 401)
		expectAuth(t, post("/login", map[string]string{"identifier": "9000000011", "password": newCred}), 200)
		expectAuth(t, authCall(router, "PUT", "/reset-password", "", map[string]string{}), 503)
	})

	t.Run("login_budgets_persist_and_span_phone_and_email_aliases", func(t *testing.T) {
		if _, err := db.Exec("UPDATE auth_rate_limits SET window_until=now()-interval '1 second'"); err != nil {
			t.Fatal(err)
		}
		for range 6 {
			expectAuth(t, post("/login", map[string]string{"identifier": "9000000011", "password": "synthetic-wrong"}), 401)
		}
		for range 4 {
			expectAuth(t, post("/login", map[string]string{"identifier": "legacy@example.invalid", "password": "synthetic-wrong"}), 401)
		}
		restart, err := emailauth.New(ctx, db, cfg, fake)
		if err != nil {
			t.Fatal(err)
		}
		expectAuth(t, authCall(NewRuntimeServer(restart), "POST", "/login", "", map[string]string{"identifier": "legacy@example.invalid", "password": newCred}), 401)
	})
}
