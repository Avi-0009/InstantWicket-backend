package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/database/dbHelper"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/Avi-0009/InstantWicket-backend/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

func TestMatchJSONDistinguishesNullAndZero(t *testing.T) {
	zero := 0
	body, err := json.Marshal(models.Match{TeamAScore: &zero})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"toss_winner_team_id": "null", "toss_decision": "null", "team_a_score": "0", "team_b_score": "null",
	} {
		if got := string(fields[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
}

func testDatabase(t *testing.T) *sqlx.DB {
	t.Helper()
	return testDatabaseWithLegacy(t, nil)
}

func testDatabaseWithLegacy(t *testing.T, afterVersion9 func(*sqlx.DB)) *sqlx.DB {
	t.Helper()
	return testDatabaseWithMigrationFixture(t, "00009_ball_partnership.up.sql", afterVersion9)
}

func testDatabaseWithMigrationFixture(t *testing.T, fixtureVersion string, fixture func(*sqlx.DB)) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("IW_INTEGRATION_DSN")
	if dsn == "" {
		t.Skip("IW_INTEGRATION_DSN is unset")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid integration DSN")
	}
	if (cfg.Host != "127.0.0.1" && cfg.Host != "::1") ||
		(cfg.Database != "instantwicket_revamp" && cfg.Database != "instantwicket_test_release") ||
		(cfg.Port != 55432 && cfg.Port != 55433) || len(cfg.Fallbacks) != 0 {
		t.Fatal("integration tests require the loopback disposable InstantWicket database and sslmode=disable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin := sqlx.NewDb(stdlib.OpenDB(*cfg), "pgx")
	t.Cleanup(func() { _ = admin.Close() })
	schema := pgx.Identifier{fmt.Sprintf("iw_release_%d", time.Now().UnixNano())}.Sanitize()
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("cannot create isolated test schema")
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(cleanup, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("failed to remove synthetic test schema")
		}
	})
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = make(map[string]string)
	}
	// A missing fixture relation must fail rather than resolve to a table in public.
	cfg.RuntimeParams["search_path"] = schema
	db := sqlx.NewDb(stdlib.OpenDB(*cfg), "pgx")
	old := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = old; _ = db.Close() })
	migrations, err := filepath.Glob("../database/migrations/*.up.sql")
	if err != nil || len(migrations) == 0 {
		t.Fatal("no migration files found")
	}
	for _, file := range migrations {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("cannot read migration %s", filepath.Base(file))
		}
		if _, err := db.ExecContext(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", filepath.Base(file), err)
		}
		if fixture != nil && filepath.Base(file) == fixtureVersion {
			fixture(db)
		}
	}
	return db
}

func TestPostgreSQLReleaseContracts(t *testing.T) {
	db := testDatabase(t)
	if err := utils.InitJWT("instantwicket-test-only-signing-key-0000"); err != nil {
		t.Fatal(err)
	}
	hash, err := utils.HashPassword("synthetic-original-password")
	if err != nil {
		t.Fatal(err)
	}
	var owner, outsider, player, teamA, teamB string
	insert := func(t *testing.T, dst *string, query string, args ...any) {
		t.Helper()
		if err := db.Get(dst, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(t *testing.T, query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	insert(t, &owner, "INSERT INTO users (name, phone_no, password) VALUES ('Synthetic Owner', '9000000001', $1) RETURNING id", hash)
	insert(t, &outsider, "INSERT INTO users (name, phone_no, password) VALUES ('Synthetic Other', '9000000002', $1) RETURNING id", hash)
	insert(t, &player, "INSERT INTO player_stats (user_id) VALUES ($1) RETURNING id", owner)
	insert(t, &teamA, "INSERT INTO teams (name, created_by) VALUES ('Synthetic A', $1) RETURNING id", owner)
	insert(t, &teamB, "INSERT INTO teams (name, created_by) VALUES ('Synthetic B', $1) RETURNING id", owner)
	match := func(status string) string {
		var id string
		insert(t, &id, "INSERT INTO matches (team_a_id, team_b_id, created_by, overs_limit, status, created_at) VALUES ($1,$2,$3,2,$4,'2026-01-01') RETURNING id", teamA, teamB, owner, status)
		return id
	}
	first, second, completed := match("ongoing"), match("ongoing"), match("completed")
	abandoned := match("abandoned")
	exec(t, "INSERT INTO player_match_stats (match_id, player_id, team_id, runs_scored, balls_played) VALUES ($1,$2,$3,12,9), ($1,$2,$4,7,5)", completed, player, teamA, teamB)
	exec(t, "INSERT INTO player_match_stats (match_id, player_id, team_id, runs_scored, balls_played) VALUES ($1,$2,$3,9,6)", first, player, teamA)
	token := func(t *testing.T, sessionOwner, claimOwner string) string {
		t.Helper()
		var session string
		insert(t, &session, "INSERT INTO user_sessions (user_id, expires_at) VALUES ($1, NOW() + INTERVAL '1 hour') RETURNING id", sessionOwner)
		token, err := utils.GenerateToken(claimOwner, session)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	router := NewRuntimeServer(nil)
	do := func(method, path, body, token string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request(method, path, body, token))
		return w
	}
	get := func(t *testing.T, path string, target any) {
		t.Helper()
		w := do(http.MethodGet, path, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: HTTP %d, want 200", path, w.Code)
		}
		if err := json.Unmarshal(w.Body.Bytes(), target); err != nil {
			t.Fatalf("GET %s: invalid JSON response: %v", path, err)
		}
	}
	t.Run("unrecorded_styles_are_readable", func(t *testing.T) {
		var detail struct {
			Stats models.PlayerStats `json:"player_stats"`
		}
		get(t, "/v1/player_stats/"+player, &detail)
		var directory struct {
			Rows []models.PlayerStats `json:"player_stats"`
		}
		get(t, "/v1/player_stats", &directory)
		if detail.Stats.ID != player || detail.Stats.BattingStyle != "" || len(directory.Rows) != 1 || directory.Rows[0].BowlingStyle != "" {
			t.Fatal("missing styles must stay unset in profile and directory")
		}
	})
	t.Run("profile_style_clear_and_atomic_failure", func(t *testing.T) {
		defer exec(t, "UPDATE player_stats SET batting_style=NULL,bowling_style=NULL WHERE id=$1", player)
		key := token(t, owner, owner)
		save := func(body string, want int) {
			t.Helper()
			if w := do("PUT", "/v1/auth/profile", body, key); w.Code != want {
				t.Fatalf("save returned %d, want %d", w.Code, want)
			}
		}
		save(`{"batting_style":"Left Handed","bowling_style":"None"}`, 200)
		save(`{"batting_style":""}`, 200)
		var ok bool
		mustGet(t, db, &ok, "SELECT COALESCE(batting_style,'')='' AND bowling_style='None' FROM player_stats WHERE id=$1", player)
		if !ok {
			t.Error("explicit clearing and omitted style not distinguished")
		}
		exec(t, "ALTER TABLE player_stats ADD CONSTRAINT test_bad_style CHECK (bowling_style <> 'invalid')")
		defer exec(t, "ALTER TABLE player_stats DROP CONSTRAINT test_bad_style")
		save(`{"name":"Unexpected","bowling_style":"invalid"}`, 500)
		mustGet(t, db, &ok, "SELECT name='Synthetic Owner' FROM users WHERE id=$1", owner)
		if !ok {
			t.Error("a rejected player write changed account details")
		}
	})
	t.Run("status_and_pagination", func(t *testing.T) {
		for _, row := range []struct {
			filter      string
			page, total int
			more        bool
			id          string
		}{
			{"ongoing", 1, 2, true, max(first, second)}, {"ongoing", 2, 2, false, min(first, second)},
			{"ongoing", 3, 2, false, ""}, {"completed", 1, 1, false, completed},
			{"abandoned", 1, 1, false, abandoned}, {"", 5, 4, false, ""},
		} {
			var result struct {
				Matches            []models.Match
				Total, Page, Limit int
				More               bool `json:"has_more"`
			}
			get(t, fmt.Sprintf("/v1/matches?status=%s&page=%d&limit=1", row.filter, row.page), &result)
			if result.Matches == nil || result.Total != row.total || result.More != row.more || result.Page != row.page || result.Limit != 1 {
				t.Fatalf("unexpected metadata for filter %q page %d", row.filter, row.page)
			}
			if row.id == "" {
				if len(result.Matches) != 0 {
					t.Fatal("page should be empty")
				}
				continue
			}
			if len(result.Matches) != 1 {
				t.Fatal("expected one match on this page")
			}
			m := result.Matches[0]
			if m.ID != row.id || m.Status == nil || *m.Status != row.filter {
				t.Fatal("wrong row or status")
			}
			if m.TossWinner != nil || m.TossDecision != nil || m.TeamAScore != nil || m.TeamBScore != nil {
				t.Fatal("unset toss or innings totals were replaced by values")
			}
		}
	})
	t.Run("match_reads_preserve_nulls_and_recorded_zero", func(t *testing.T) {
		var matchID string
		insert(t, &matchID, `INSERT INTO matches (team_a_id, team_b_id, created_by, overs_limit,
			status, allow_common_player, allow_solo_batting, created_at)
			VALUES ($1, $2, $3, 2, NULL, NULL, NULL, '2026-01-02') RETURNING id`, teamA, teamB, owner)
		exec(t, `INSERT INTO innings (match_id, innings_no, batting_team_id, bowling_team_id)
			VALUES ($1, 1, $2, $3)`, matchID, teamA, teamB)
		exec(t, `INSERT INTO match_players (match_id, team_id, player_id, is_captain, is_wicket_keeper)
			VALUES ($1, $2, $3, NULL, TRUE)`, matchID, teamA, player)

		var detail struct{ Match map[string]json.RawMessage }
		get(t, "/v1/matches/"+matchID, &detail)
		for _, field := range []string{"toss_winner_team_id", "toss_decision", "allow_common_player", "allow_solo_batting",
			"status", "winner_team_id", "score", "team_b_score", "team_b_wickets", "team_b_balls"} {
			if string(detail.Match[field]) != "null" {
				t.Errorf("detail field %s must be JSON null", field)
			}
		}
		for _, field := range []string{"team_a_score", "team_a_wickets", "team_a_balls"} {
			if string(detail.Match[field]) != "0" {
				t.Errorf("detail field %s must retain its recorded zero", field)
			}
		}
		var roster []models.MatchPlayer
		if err := json.Unmarshal(detail.Match["team_a_players"], &roster); err != nil || len(roster) != 1 ||
			roster[0].ID != player || roster[0].IsCaptain != nil || roster[0].IsWicketKeeper == nil || !*roster[0].IsWicketKeeper {
			t.Fatal("match detail lost a roster entry with a nullable flag")
		}

		var list struct{ Matches []models.Match }
		get(t, "/v1/matches?limit=1", &list)
		if len(list.Matches) != 1 || list.Matches[0].ID != matchID || list.Matches[0].Status != nil ||
			list.Matches[0].TossWinner != nil || list.Matches[0].TeamAScore == nil || *list.Matches[0].TeamAScore != 0 ||
			list.Matches[0].TeamBScore != nil {
			t.Fatal("match list lost the recorded zero or filled an unknown field")
		}

		exec(t, "UPDATE matches SET status = 'completed', toss_winner_team_id = $2, toss_decision = 'bat' WHERE id = $1", matchID, teamA)
		exec(t, "UPDATE innings SET total_runs = 8 WHERE match_id = $1", matchID)
		var known struct{ Match models.Match }
		get(t, "/v1/matches/"+matchID, &known)
		if known.Match.WinnerTeamID != nil || known.Match.TossWinner == nil || *known.Match.TossWinner != teamA ||
			known.Match.TossDecision == nil || *known.Match.TossDecision != "bat" {
			t.Fatal("detail must preserve a recorded toss without inferring a winner from a missing innings")
		}
		exec(t, "INSERT INTO innings (match_id, innings_no, batting_team_id, bowling_team_id) VALUES ($1, 2, $2, $3)", matchID, teamB, teamA)
		get(t, "/v1/matches/"+matchID, &known)
		if known.Match.WinnerTeamID == nil || *known.Match.WinnerTeamID != teamA {
			t.Fatal("detail failed to resolve the winner once both innings had recorded totals")
		}
	})
	t.Run("empty_and_two_team_history", func(t *testing.T) {
		var history struct{ Matches []models.PlayerMatchSummary }
		get(t, "/v1/player_stats/"+outsider+"/matches", &history)
		if history.Matches == nil || len(history.Matches) != 0 {
			t.Fatal("expected an empty array")
		}
		checkCompleted := func(wantMVP bool) {
			t.Helper()
			get(t, "/v1/player_stats/"+owner+"/matches", &history)
			if len(history.Matches) != 2 {
				t.Fatal("expected one summary per match")
			}
			for _, row := range history.Matches {
				if row.MatchID != completed {
					continue
				}
				if row.RunsScored != 19 || row.BallsPlayed != 14 || row.TeamID != teamA {
					t.Errorf("incorrect combined figures or display side: %d runs, %d balls, team A: %t",
						row.RunsScored, row.BallsPlayed, row.TeamID == teamA)
				}
				if row.IsMVP != wantMVP {
					t.Errorf("history MVP = %t, want recorded award = %t", row.IsMVP, wantMVP)
				}
				return
			}
			t.Fatal("history omitted the two-team match")
		}
		checkCompleted(false)
		exec(t, "UPDATE matches SET man_of_match = $2 WHERE id = $1", completed, player)
		checkCompleted(true)
		get(t, "/v1/player_stats/"+player+"/matches?limit=1&page=2", &history)
		if len(history.Matches) != 1 {
			t.Fatal("history pagination did not return its second row")
		}
	})
	t.Run("reset_does_not_change_password", func(t *testing.T) {
		w := do(http.MethodPut, "/v1/auth/reset-password", `{"phone_no":"9000000001","password":"synthetic-unwanted-password"}`, "")
		var after string
		insert(t, &after, "SELECT password FROM users WHERE id = $1", owner)
		if w.Code != http.StatusServiceUnavailable || after != hash {
			t.Fatal("reset containment failed")
		}
	})
	t.Run("public_search_omits_private_fields", func(t *testing.T) {
		var result struct{ Players []map[string]interface{} }
		get(t, "/v1/player_stats/search?q=Synthetic+Owner", &result)
		if len(result.Players) != 1 {
			t.Fatal("public name search did not return the synthetic player")
		}
		for _, field := range []string{"user_id", "phone_no"} {
			if _, exists := result.Players[0][field]; exists {
				t.Fatalf("public search returned %s", field)
			}
		}
		get(t, "/v1/player_stats/search?q=9000000001", &result)
		if len(result.Players) != 0 {
			t.Fatal("public search matched a synthetic phone number")
		}
		w := do(http.MethodGet, "/v1/player_stats/search?q=9000000001", "", token(t, outsider, outsider))
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Players) != 1 ||
			result.Players[0]["user_id"] != owner || result.Players[0]["phone_no"] != "******0001" {
			t.Fatal("authenticated picker did not preserve its existing contract")
		}
	})
	t.Run("authorization_and_completion", func(t *testing.T) {
		if w := do(http.MethodGet, "/v1/health", "", ""); w.Code != http.StatusOK {
			t.Fatal("backend is not ready")
		}
		otherToken, ownerToken := token(t, outsider, outsider), token(t, owner, owner)
		w := do(http.MethodPut, "/v1/auth/profile", `{"name":"Synthetic Change"}`, token(t, outsider, owner))
		if w.Code != http.StatusUnauthorized {
			t.Fatal("mismatched session was accepted")
		}
		w = do(http.MethodPut, "/v1/player_stats/"+player, `{"batting_style":"Left Handed"}`, otherToken)
		var changed bool
		if err := db.Get(&changed, "SELECT batting_style IS NOT NULL FROM player_stats WHERE id = $1", player); err != nil || changed || w.Code != http.StatusForbidden {
			t.Fatal("cross-account player profile update was not rejected")
		}
		path := "/v1/scoring/match/" + first + "/complete"
		if w := do(http.MethodPost, path, "", ownerToken); w.Code != http.StatusConflict {
			t.Fatalf("unfinished match: wanted 409, got %d", w.Code)
		}
		exec(t, `INSERT INTO innings(match_id,innings_no,batting_team_id,bowling_team_id,total_runs,status,completion_reason)
 VALUES($1,1,$2,$3,9,'completed','overs_limit'),($1,2,$3,$2,8,'completed','overs_limit')`, first, teamA, teamB)
		for _, action := range []struct {
			token  string
			status int
		}{
			{"", 401}, {otherToken, 403}, {ownerToken, 200}, {ownerToken, 200},
		} {
			if w := do(http.MethodPost, path, "", action.token); w.Code != action.status {
				t.Fatalf("complete: want %d, got %d", action.status, w.Code)
			}
		}
		var totals struct {
			Matches int `db:"career_matches"`
			Runs    int `db:"career_runs"`
		}
		if err := db.Get(&totals, "SELECT career_matches, career_runs FROM player_stats WHERE id = $1", player); err != nil ||
			totals.Matches != 1 || totals.Runs != 9 {
			t.Fatal("career stats did not apply exactly once")
		}
		if w := do(http.MethodPost, "/v1/scoring/undo/"+first, "", ownerToken); w.Code != http.StatusConflict {
			t.Fatal("undo could reopen a finalized match")
		}
	})
	t.Run("concurrent_legal_delivery_is_recorded_once", func(t *testing.T) {
		var bowler, innings string
		insert(t, &bowler, "INSERT INTO player_stats (user_id) VALUES ($1) RETURNING id", outsider)
		exec(t, "INSERT INTO match_players (match_id,team_id,player_id) VALUES ($1,$2,$3),($1,$4,$5)", second, teamA, player, teamB, bowler)
		exec(t, "INSERT INTO player_match_stats (match_id,team_id,player_id) VALUES ($1,$2,$3),($1,$4,$5)", second, teamA, player, teamB, bowler)
		insert(t, &innings, "INSERT INTO innings (match_id,innings_no,batting_team_id,bowling_team_id,status) VALUES ($1,1,$2,$3,'ongoing') RETURNING id", second, teamA, teamB)
		exec(t, "INSERT INTO live_match_stats (match_id,innings_id,batting_team_id,bowling_team_id) VALUES ($1,$2,$3,$4)", second, innings, teamA, teamB)
		ownerToken := token(t, owner, owner)
		payload := fmt.Sprintf(`{"innings_id":%q,"over_number":0,"ball_number":1,"is_legal_ball":true,"striker_id":%q,"bowler_id":%q,"runs_from_bat":1}`, innings, player, bowler)
		var wg sync.WaitGroup
		var statuses [2]int
		for i := range statuses {
			wg.Go(func() { statuses[i] = do(http.MethodPost, "/v1/scoring/ball", payload, ownerToken).Code })
		}
		wg.Wait()
		var balls int
		if err := db.Get(&balls, "SELECT COUNT(*) FROM balls WHERE innings_id = $1", innings); err != nil || balls != 1 ||
			min(statuses[0], statuses[1]) != http.StatusOK || max(statuses[0], statuses[1]) != http.StatusConflict {
			t.Fatalf("duplicate legal delivery was not rejected: %v", statuses)
		}
	})
	t.Run("count_failure_is_not_a_successful_empty_page", func(t *testing.T) {
		exec(t, "ALTER TABLE matches RENAME TO iw_test_matches_hidden")
		t.Cleanup(func() { exec(t, "ALTER TABLE iw_test_matches_hidden RENAME TO matches") })
		_, _, err := dbHelper.GetMatches(context.Background(), 10, 0, "", nil)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42P01" || !strings.HasPrefix(err.Error(), "count matches: ") {
			t.Fatalf("fixture did not cause an undefined table in the count query: %v", err)
		}
		w := do(http.MethodGet, "/v1/matches", "", "")
		if w.Code != http.StatusInternalServerError || w.Body.String() != `{"error":"failed to fetch matches"}` {
			t.Fatalf("count failure returned HTTP %d, want %d with the sanitized error", w.Code, http.StatusInternalServerError)
		}
	})
}
