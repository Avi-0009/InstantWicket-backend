package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/Avi-0009/InstantWicket-backend/utils"
)

func TestPostgreSQLHomepageMatches(t *testing.T) {
	db := testDatabase(t)
	if err := utils.InitJWT("synthetic-homepage-test-signing-key"); err != nil {
		t.Fatal(err)
	}
	insert := func(query string, args ...any) string {
		t.Helper()
		var id string
		if err := db.Get(&id, query, args...); err != nil {
			t.Fatal(err)
		}
		return id
	}
	account := func(phone string) string {
		return insert("INSERT INTO users(name,phone_no) VALUES ('Synthetic homepage fixture', $1) RETURNING id", phone)
	}
	host, umpire, member, outsider := account("8110000001"), account("8110000002"), account("8110000003"), account("8110000004")
	player := insert("INSERT INTO player_stats(user_id) VALUES ($1) RETURNING id", member)
	a := insert("INSERT INTO teams(name,created_by) VALUES ('Home XI',$1) RETURNING id", host)
	b := insert("INSERT INTO teams(name,created_by) VALUES ('Visitors XI',$1) RETURNING id", host)
	fixture := func(creator string, ump any, status string) string {
		return insert(`INSERT INTO matches(team_a_id,team_b_id,created_by,umpire_id,overs_limit,status,created_at)
			VALUES ($1,$2,$3,$4,2,$5,'2026-01-01') RETURNING id`, a, b, creator, ump, status)
	}
	shared, both, external := fixture(host, umpire, "ongoing"), fixture(host, host, "completed"), fixture(outsider, nil, "ongoing")
	if _, err := db.Exec("INSERT INTO match_players(match_id,team_id,player_id) VALUES ($1,$2,$3)", shared, a, player); err != nil {
		t.Fatal(err)
	}
	token := func(id string) string {
		sid := insert("INSERT INTO user_sessions(user_id,expires_at) VALUES ($1,now()+interval '1 hour') RETURNING id", id)
		session, err := utils.GenerateToken(id, sid)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	hostToken, umpireToken, memberToken, outsiderToken := token(host), token(umpire), token(member), token(outsider)
	router := NewRuntimeServer(nil)
	get := func(t *testing.T, path, session string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request(http.MethodGet, path, "", session))
		if w.Code != status {
			t.Fatalf("GET returned %d, want %d", w.Code, status)
		}
		return w
	}
	check := func(t *testing.T, path, session string, total int, more bool, want ...string) {
		t.Helper()
		w := get(t, path, session, http.StatusOK)
		var out struct {
			Matches []models.Match
			Total   int
			HasMore bool `json:"has_more"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Matches == nil || len(out.Matches) != len(want) || out.Total != total || out.HasMore != more {
			t.Fatalf("count or pagination mismatch: %d matches, total %d, more %v", len(out.Matches), out.Total, out.HasMore)
		}
		for i, id := range want {
			if out.Matches[i].ID != id {
				t.Fatal("unexpected match on page")
			}
		}
	}
	t.Run("host_and_umpire_are_scoped_and_deduplicated", func(t *testing.T) {
		check(t, "/v1/matches/mine?limit=1", hostToken, 2, true, max(shared, both))
		check(t, "/v1/matches/mine?limit=1&page=2", hostToken, 2, false, min(shared, both))
		check(t, "/v1/matches/mine?limit=1&page=3", hostToken, 2, false)
		check(t, "/v1/matches/mine?status=completed", hostToken, 1, false, both)
		check(t, "/v1/matches/mine", umpireToken, 1, false, shared)
		if w := get(t, "/v1/matches/mine", hostToken, 200); w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("private list is cacheable")
		}
	})
	t.Run("player_guest_and_query_override_cannot_expand_scope", func(t *testing.T) {
		check(t, "/v1/matches/mine?user_id="+host+"&created_by="+host+"&umpire_id="+umpire, memberToken, 0, false)
		check(t, "/v1/matches/mine?user_id="+host, outsiderToken, 1, false, external)
		get(t, "/v1/matches/mine?user_id="+host, "", http.StatusUnauthorized)
		get(t, "/v1/matches/mine?status=invalid", hostToken, http.StatusBadRequest)
		check(t, "/v1/matches?status=ongoing", "", 2, false, max(shared, external), min(shared, external))
		get(t, "/v1/matches/"+shared, "", http.StatusOK)
	})
	t.Run("current_assignment_is_reflected_on_next_read", func(t *testing.T) {
		if _, err := db.Exec("UPDATE matches SET umpire_id=$2 WHERE id=$1", shared, outsider); err != nil {
			t.Fatal(err)
		}
		check(t, "/v1/matches/mine", umpireToken, 0, false)
		check(t, "/v1/matches/mine", outsiderToken, 2, false, max(shared, external), min(shared, external))
	})
}
