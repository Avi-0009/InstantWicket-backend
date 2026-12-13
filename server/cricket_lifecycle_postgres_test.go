package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Avi-0009/InstantWicket-backend/database/dbHelper"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/Avi-0009/InstantWicket-backend/utils"
)

func TestPostgreSQLCricketLifecycle(t *testing.T) {
	db := testDatabase(t)
	ctx := context.Background()
	if err := utils.InitJWT("synthetic-cricket-lifecycle-key-2026"); err != nil {
		t.Fatal(err)
	}
	match, a, b, c, teamA, teamB, d := scoringFixture(t, db, "860000011")
	var creator, session string
	mustGet(t, db, &creator, "SELECT created_by FROM matches WHERE id=$1", match)
	mustGet(t, db, &session, "INSERT INTO user_sessions(user_id,expires_at) VALUES($1,now()+interval '1 hour') RETURNING id", creator)
	token, err := utils.GenerateToken(creator, session)
	if err != nil {
		t.Fatal(err)
	}
	router := NewRuntimeServer(nil)
	post := func(t *testing.T, path string, payload any, want int) *httptest.ResponseRecorder {
		t.Helper()
		content, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request("POST", path, string(content), token))
		if w.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w
	}
	t.Run("rejects duplicate or unplayable squads", func(t *testing.T) {
		player := models.MatchPlayerInput{ID: a, Name: "Synthetic player"}
		setup := models.StartLiveMatchRequest{TeamAName: "Synthetic A", TeamBName: "Synthetic B", TeamAPlayers: []models.MatchPlayerInput{player, player},
			TeamBPlayers: []models.MatchPlayerInput{{ID: b, Name: "Synthetic B"}, {ID: d, Name: "Synthetic D"}}, TossWinner: "A", TossDecision: "bat", OversLimit: 10}
		post(t, "/v1/matches/match", setup, 400)
	})
	if _, err := db.Exec("UPDATE matches SET toss_winner_team_id=$2,toss_decision='bat' WHERE id=$1", match, teamA); err != nil {
		t.Fatal(err)
	}
	t.Run("toss and early completion", func(t *testing.T) {
		post(t, "/v1/scoring/start", models.StartInningsRequest{MatchID: match, InningsNo: 1, BattingTeamID: teamB, BowlingTeamID: teamA}, 409)
		post(t, "/v1/scoring/match/"+match+"/complete", nil, 409)
	})
	if t.Failed() {
		return
	}
	first := models.StartInningsRequest{MatchID: match, InningsNo: 1, BattingTeamID: teamA, BowlingTeamID: teamB, StrikerID: &a, NonStrikerID: &c, BowlerID: &b}
	innings, err := dbHelper.StartInnings(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("invalid roles and extras are atomic", func(t *testing.T) {
		ball := models.RecordBallRequest{InningsID: innings, StrikerID: b, NonStrikerID: &c, BowlerID: d, BallNumber: 1, IsLegalBall: true}
		post(t, "/v1/scoring/ball", ball, 409)
		ball.StrikerID, ball.BowlerID, ball.Extras = a, b, 1
		post(t, "/v1/scoring/ball", ball, 400)
		var count int
		mustGet(t, db, &count, "SELECT count(*) FROM balls WHERE innings_id=$1", innings)
		if count != 0 {
			t.Fatal("invalid ball changed the ledger")
		}
	})
	t.Run("no ball rotates and free hit rejects bowled", func(t *testing.T) {
		kind := "no_ball"
		ball := models.RecordBallRequest{InningsID: innings, StrikerID: a, NonStrikerID: &c, BowlerID: b, BallNumber: 1, RunsFromBat: 1, Extras: 1, ExtraType: &kind}
		post(t, "/v1/scoring/ball", ball, 200)
		board, err := dbHelper.GetLiveScoreboard(match)
		if err != nil || board.StrikerID == nil || *board.StrikerID != c || board.LegalBalls != 0 || board.CurrentScore != 2 {
			t.Fatalf("invalid no-ball rotation or score: %+v %v", board, err)
		}
		wicket := "bowled"
		ball.StrikerID, ball.NonStrikerID, ball.IsLegalBall, ball.RunsFromBat, ball.Extras, ball.ExtraType = c, &a, true, 0, 0, nil
		ball.IsWicket, ball.WicketType, ball.OutPlayerID = true, &wicket, &c
		out := post(t, "/v1/scoring/ball", ball, 409)
		if !bytes.Contains(out.Body.Bytes(), []byte("free hit")) {
			t.Fatal("missing free hit restriction")
		}
	})
	t.Run("stale undo cannot remove another scorer's delivery", func(t *testing.T) {
		before, err := dbHelper.GetLiveScoreboard(match)
		if err != nil || before.LatestDeliveryID == nil {
			t.Fatal("missing first delivery")
		}
		post(t, "/v1/scoring/ball", models.RecordBallRequest{
			InningsID: innings, StrikerID: c, NonStrikerID: &a, BowlerID: b, BallNumber: 1, IsLegalBall: true,
		}, 200)
		current, err := dbHelper.GetLiveScoreboard(match)
		if err != nil || current.LatestDeliveryID == nil {
			t.Fatal("missing second delivery")
		}
		path := "/v1/scoring/undo/" + match + "?expected_delivery_id="
		post(t, path+*before.LatestDeliveryID, nil, 409)
		post(t, path+*current.LatestDeliveryID, nil, 200)
		post(t, path+*current.LatestDeliveryID, nil, 409)
		after, err := dbHelper.GetLiveScoreboard(match)
		if err != nil || after.LatestDeliveryID == nil || *after.LatestDeliveryID != *before.LatestDeliveryID {
			t.Fatal("stale undo changed the ledger")
		}
	})
}
