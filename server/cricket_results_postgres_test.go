package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/Avi-0009/InstantWicket-backend/utils"
)

func TestPostgreSQLMatchResults(t *testing.T) {
	db := testDatabase(t)
	if err := utils.InitJWT("synthetic-match-results-signing-key"); err != nil {
		t.Fatal(err)
	}
	router := NewRuntimeServer(nil)
	for index, outcome := range []string{"chase", "defended", "tie", "abandon", "solo-common", "common", "minimum"} {
		t.Run(outcome, func(t *testing.T) {
			original, a, b, c, _, _, d := scoringFixture(t, db, fmt.Sprintf("86000002%d", index))
			var host, umpire string
			mustGet(t, db, &host, "SELECT created_by FROM matches WHERE id=$1", original)
			mustGet(t, db, &umpire, "SELECT user_id FROM player_stats WHERE id=$1", b)
			login := func(id string) string {
				t.Helper()
				var sid string
				mustGet(t, db, &sid, "INSERT INTO user_sessions(user_id,expires_at) VALUES($1,now()+interval '1 hour') RETURNING id", id)
				s, err := utils.GenerateToken(id, sid)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			hostToken, umpireToken := login(host), login(umpire)
			call := func(method, path string, input any, token string) *httptest.ResponseRecorder {
				data, _ := json.Marshal(input)
				w := httptest.NewRecorder()
				router.ServeHTTP(w, request(method, path, string(data), token))
				return w
			}
			expect := func(method, path string, input any, token string, status int) *httptest.ResponseRecorder {
				t.Helper()
				w := call(method, path, input, token)
				if w.Code != status {
					t.Fatalf("%s returned %d, expected %d: %s", path, w.Code, status, w.Body.String())
				}
				return w
			}
			player := func(id string) models.MatchPlayerInput {
				return models.MatchPlayerInput{ID: id, Name: "Synthetic fixture player"}
			}
			var requestID string
			mustGet(t, db, &requestID, "SELECT gen_random_uuid()")
			setup := models.StartLiveMatchRequest{RequestID: requestID, TeamAName: "Synthetic Ash", TeamBName: "Synthetic Birch", TeamAPlayers: []models.MatchPlayerInput{player(a), player(c)},
				TeamBPlayers: []models.MatchPlayerInput{player(b), player(d)}, TossWinner: "A", TossDecision: "bat", OversLimit: 1, UmpireID: umpire}
			if outcome == "solo-common" || outcome == "common" {
				setup.AllowSoloBatting, setup.AllowCommonPlayer = outcome == "solo-common", true
				setup.TeamBPlayers = []models.MatchPlayerInput{player(c), player(b), player(d)}
			}
			if outcome == "minimum" {
				setup.AllowSoloBatting = true
				setup.TeamAPlayers = setup.TeamAPlayers[:1]
				setup.TeamBPlayers = setup.TeamBPlayers[:1]
			}

			decodeID := func(w *httptest.ResponseRecorder) (result struct {
				Match   models.Match
				Innings string `json:"innings_id"`
			}) {
				t.Helper()
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				return
			}
			var responses [2]*httptest.ResponseRecorder
			var group sync.WaitGroup
			for i := range responses {
				group.Go(func() { responses[i] = call("POST", "/v1/matches/match", setup, hostToken) })
			}
			group.Wait()
			if responses[0].Code != 201 || responses[1].Code != 201 {
				t.Fatalf("create/retry returned %d, %d", responses[0].Code, responses[1].Code)
			}
			fixture := decodeID(responses[0]).Match
			if fixture.ID == "" || fixture.ID != decodeID(responses[1]).Match.ID {
				t.Fatal("repeated creation produced a new fixture")
			}
			modified := setup
			modified.OversLimit = 2
			expect("POST", "/v1/matches/match", modified, hostToken, 409)
			completePath := "/v1/scoring/match/" + fixture.ID + "/complete"
			if outcome == "abandon" {
				expect("POST", completePath, models.FinishMatchRequest{Abandon: true}, hostToken, 200)
				result := decodeID(expect("GET", "/v1/matches/"+fixture.ID, nil, "", 200)).Match
				if result.ResultType == nil || *result.ResultType != "no_result" || result.WinnerTeamID != nil {
					t.Fatal("abandonment assigned a winner")
				}
				return
			}
			start := func(number int, bat, bowl string, striker, partner, bowler *string) string {
				return decodeID(expect("POST", "/v1/scoring/start", models.StartInningsRequest{MatchID: fixture.ID, InningsNo: number, BattingTeamID: bat, BowlingTeamID: bowl,
					StrikerID: striker, NonStrikerID: partner, BowlerID: bowler}, hostToken, 200)).Innings
			}
			firstPartner, secondPartner := &c, &d
			if outcome == "minimum" {
				firstPartner, secondPartner = nil, nil
			}
			first := start(1, fixture.TeamAID, fixture.TeamBID, &a, firstPartner, &b)
			delivery := func(input models.RecordBallRequest, token string, code int) {
				t.Helper()
				expect("POST", "/v1/scoring/ball", input, token, code)
			}
			zero := int64(0)
			extra := "no_ball"
			before := models.RecordBallRequest{InningsID: first, StrikerID: a, NonStrikerID: firstPartner, BowlerID: b, BallNumber: 1,
				ExpectedDeliverySequence: &zero, Extras: 1, ExtraType: &extra}
			var races [2]*httptest.ResponseRecorder
			group.Go(func() { races[0] = call("POST", "/v1/scoring/ball", before, hostToken) })
			group.Go(func() { races[1] = call("POST", "/v1/scoring/ball", before, umpireToken) })
			group.Wait()
			if a, b := races[0].Code, races[1].Code; (a != 200 || b != 409) && (a != 409 || b != 200) {
				t.Fatalf("concurrent wide-position edits: %d and %d", a, b)
			}
			expect("POST", "/v1/scoring/undo/"+fixture.ID, nil, hostToken, 200)
			if outcome == "solo-common" {
				retirementPath := "/v1/scoring/innings/" + first + "/retirement"
				expect("POST", retirementPath, map[string]any{"player_id": c, "expected_delivery_sequence": 0}, hostToken, 200)
				bye := "bye"
				delivery(models.RecordBallRequest{InningsID: first, StrikerID: a, BowlerID: b, BallNumber: 1, Extras: 2, ExtraType: &extra, NoBallExtraType: &bye}, hostToken, 200)
				var conceded, wickets int
				mustGet(t, db, &conceded, "SELECT runs_conceded FROM player_match_stats WHERE match_id=$1 AND team_id=$2 AND player_id=$3", fixture.ID, fixture.TeamBID, b)
				mustGet(t, db, &wickets, "SELECT total_wickets FROM innings WHERE id=$1", first)
				if conceded != 1 || wickets != 0 {
					t.Fatal("no-ball byes or retired hurt credited incorrectly")
				}
				expect("POST", "/v1/scoring/undo/"+fixture.ID, nil, hostToken, 200)
				var seq int64
				mustGet(t, db, &seq, "SELECT COALESCE(max(delivery_seq),0) FROM balls WHERE innings_id=$1", first)
				expect("POST", retirementPath, map[string]any{"player_id": c, "return": true, "expected_delivery_sequence": seq}, hostToken, 200)
				wicket := "bowled"
				delivery(models.RecordBallRequest{InningsID: first, StrikerID: a, NonStrikerID: &c, BowlerID: b, BallNumber: 1, IsLegalBall: true, IsWicket: true, WicketType: &wicket, OutPlayerID: &a}, hostToken, 200)
				delivery(models.RecordBallRequest{InningsID: first, StrikerID: c, BowlerID: b, BallNumber: 2, IsLegalBall: true, IsWicket: true, WicketType: &wicket, OutPlayerID: &c}, hostToken, 200)
				expect("POST", "/v1/scoring/start", models.StartInningsRequest{MatchID: fixture.ID, InningsNo: 2, BattingTeamID: fixture.TeamBID, BowlingTeamID: fixture.TeamAID,
					StrikerID: &b, NonStrikerID: &d, BowlerID: &c}, hostToken, 200)
				var second string
				mustGet(t, db, &second, "SELECT id FROM innings WHERE match_id=$1 AND innings_no=2", fixture.ID)
				delivery(models.RecordBallRequest{InningsID: second, StrikerID: b, NonStrikerID: &d, BowlerID: c, BallNumber: 1, IsLegalBall: true, RunsFromBat: 1}, hostToken, 200)
			} else {
				runs := 2
				if outcome == "tie" {
					runs = 0
				}
				delivery(models.RecordBallRequest{InningsID: first, StrikerID: a, NonStrikerID: firstPartner, BowlerID: b, BallNumber: 1, IsLegalBall: true, RunsFromBat: runs}, hostToken, 200)
				expect("POST", "/v1/scoring/innings/"+first+"/complete", nil, hostToken, 200)
				second := start(2, fixture.TeamBID, fixture.TeamAID, &b, secondPartner, &a)
				chase := models.RecordBallRequest{InningsID: second, StrikerID: b, NonStrikerID: secondPartner, BowlerID: a, BallNumber: 1, IsLegalBall: true}
				if outcome == "chase" {
					chase.RunsFromBat = 3
				} else {
					wicket := "bowled"
					chase.IsWicket, chase.WicketType, chase.OutPlayerID = true, &wicket, &b
				}
				delivery(chase, umpireToken, 200)
				if outcome == "common" {
					chase.StrikerID, chase.OutPlayerID, chase.BallNumber = c, &c, 2
					delivery(chase, hostToken, 200)
				}
			}
			award := c
			if outcome == "minimum" {
				award = a
			}
			for range 2 {
				expect("POST", completePath, models.FinishMatchRequest{PlayerOfMatchID: &award}, hostToken, 200)
			}
			result := decodeID(expect("GET", "/v1/matches/"+fixture.ID, nil, "", 200)).Match
			kind := map[string]string{"chase": "wickets", "defended": "runs", "tie": "tie", "solo-common": "wickets", "common": "runs", "minimum": "runs"}[outcome]
			if result.ResultType == nil || *result.ResultType != kind {
				t.Fatalf("result type must be %s", kind)
			}
			if kind == "tie" && (result.WinnerTeamID != nil || result.ResultMargin != nil) {
				t.Fatal("tie incorrectly has a winner or margin")
			}
			if kind != "tie" && (result.WinnerTeamID == nil || result.ResultMargin == nil || *result.ResultMargin < 1) {
				t.Fatal("win missing winner or margin")
			}
			var stats struct {
				Played int `db:"career_matches"`
				Wins   int `db:"career_matches_won"`
				Losses int `db:"career_matches_lost"`
				Awards int `db:"career_mvps"`
			}
			mustGet(t, db, &stats, "SELECT career_matches,career_matches_won,career_matches_lost,career_mvps FROM player_stats WHERE id=$1", award)
			if stats.Played != 1 || stats.Awards != 1 || ((outcome == "tie" || outcome == "solo-common" || outcome == "common") && (stats.Wins != 0 || stats.Losses != 0)) {
				t.Fatalf("wrong career aggregation: %+v", stats)
			}
		})
	}
}
