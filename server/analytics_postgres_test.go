package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Avi-0009/InstantWicket-backend/database/dbHelper"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/jmoiron/sqlx"
)

func TestPostgreSQLDeliveryAnalytics(t *testing.T) {
	var legacyMatch, legacyInn, legacyBall string
	db := testDatabaseWithLegacy(t, func(db *sqlx.DB) {
		var player, other string
		legacyMatch, player, other, _, _, _, _ = scoringFixture(t, db, "880000000")
		mustGet(t, db, &legacyInn, `INSERT INTO innings (match_id,innings_no,batting_team_id,bowling_team_id,total_runs,total_wickets,legal_balls)
   SELECT id,1,team_a_id,team_b_id,12,1,9 FROM matches WHERE id=$1 RETURNING id`, legacyMatch)
		mustGet(t, db, &legacyBall, `INSERT INTO balls (innings_id,over_number,ball_number,striker_id,bowler_id,runs_from_bat,total_runs)
   VALUES($1,1,2,$2,$3,4,4) RETURNING id`, legacyInn, player, other)
	})
	ctx := context.Background()
	match, a, b, c, teamA, teamB, d := scoringFixture(t, db, "880000001")
	innings, err := dbHelper.StartInnings(ctx, models.StartInningsRequest{MatchID: match, InningsNo: 1, BattingTeamID: teamA, BowlingTeamID: teamB})
	if err != nil {
		t.Fatal(err)
	}
	base := models.RecordBallRequest{InningsID: innings, OverNumber: 0, BallNumber: 1, StrikerID: a, NonStrikerID: &c, BowlerID: b, Extras: 1}
	wide := "wide"
	noBall := "no_ball"
	bye := "bye"
	legBye := "leg_bye"
	runout := "run_out"
	zero, four, six := 0, 4, 6
	base.ExtraType = &wide
	base.BoundaryRuns = &zero
	requestID := func(input *models.RecordBallRequest) { mustGet(t, db, &input.RequestID, "SELECT gen_random_uuid()") }
	requestID(&base)
	var wg sync.WaitGroup
	var receipts [2]models.DeliveryReceipt
	var outcomes [2]error
	for i := range receipts {
		wg.Go(func() { receipts[i], outcomes[i] = dbHelper.RecordBallWithReceipt(ctx, base) })
	}
	wg.Wait()
	if outcomes[0] != nil || outcomes[1] != nil || receipts[0].ID == "" || receipts[0].ID != receipts[1].ID || receipts[0].Replayed == receipts[1].Replayed {
		t.Fatalf("concurrent duplicate did not return the same delivery: %v", outcomes)
	}
	conflicting := base
	conflicting.Extras = 2
	if _, err = dbHelper.RecordBallWithReceipt(ctx, conflicting); !errors.Is(err, dbHelper.ErrDeliveryRequestConflict) {
		t.Fatalf("conflicting key: %v", err)
	}
	submit := func(input models.RecordBallRequest) (models.DeliveryReceipt, models.RecordBallRequest) {
		t.Helper()
		requestID(&input)
		receipt, err := dbHelper.RecordBallWithReceipt(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		return receipt, input
	}
	distinct, _ := submit(base)
	if distinct.ID == receipts[0].ID || distinct.Sequence <= receipts[0].Sequence {
		t.Fatal("a separate wide was deduplicated")
	}
	nb := base
	nb.ExtraType = &noBall
	nb.RunsFromBat = 4
	nb.BoundaryRuns = &four
	nb1, _ := submit(nb)
	nb2, _ := submit(nb)
	if nb1.ID == nb2.ID || nb1.Sequence >= nb2.Sequence {
		t.Fatal("two no-balls were deduplicated")
	}
	board, err := dbHelper.GetLiveScoreboard(match)
	if err != nil || board == nil || board.LegalBalls != 0 || board.CurrentScore != 12 || board.NextFreeHit == nil || !*board.NextFreeHit {
		t.Fatalf("illegal balls or free hit: %v", err)
	}
	ball := base
	ball.IsLegalBall = true
	ball.ExtraType = &bye
	submit(ball)
	ball.BallNumber = 2
	ball.ExtraType = &legBye
	ball.StrikerID, ball.NonStrikerID = c, &a
	submit(ball)
	ball.StrikerID, ball.NonStrikerID = a, &c
	ball.ExtraType = nil
	ball.Extras = 0
	ball.BallNumber = 3
	ball.RunsFromBat = 6
	ball.BoundaryRuns = &six
	submit(ball)
	ball.BallNumber = 4
	ball.RunsFromBat = 0
	ball.BoundaryRuns = &zero
	ball.IsWicket = true
	ball.OutPlayerID = &a
	ball.WicketType = &runout
	wicket, sent := submit(ball)
	score, err := dbHelper.MatchAnalytics(ctx, match)
	if err != nil || len(score) != 1 {
		t.Fatalf("first innings analytics: %v", err)
	}
	first := score[0]
	if first.Coverage != "complete" || len(first.Falls) != 1 || first.Breakdown["boundary"] != 14 ||
		first.Breakdown["bye"] != 1 || first.Breakdown["leg_bye"] != 1 || first.Overs[0].Runs != 20 ||
		first.Partnerships[0].Runs != 20 || first.Points[0].CurrentRate != nil {
		t.Fatalf("first innings record: %+v", first)
	}
	if err = dbHelper.UndoLastBall(ctx, match); err != nil {
		t.Fatal(err)
	}
	replay, err := dbHelper.RecordBallWithReceipt(ctx, sent)
	if err != nil || !replay.Replayed || !replay.Undone || replay.ID != wicket.ID {
		t.Fatalf("undone request receipt: %+v, %v", replay, err)
	}
	var audited int
	mustGet(t, db, &audited, "SELECT count(*) FROM scoring_delivery_undos WHERE delivery_id=$1", wicket.ID)
	if audited != 1 {
		t.Fatal("missing undo audit")
	}
	ball.IsWicket = false
	ball.OutPlayerID = nil
	ball.WicketType = nil
	for _, position := range []int{4, 5, 6} {
		ball.BallNumber = position
		submit(ball)
	}
	ball.OverNumber = 1
	ball.StrikerID, ball.NonStrikerID, ball.BowlerID = c, &a, d
	ball.BallNumber = 1
	submit(ball)
	if err = dbHelper.CompleteInnings(ctx, innings); err != nil {
		t.Fatal(err)
	}
	board, err = dbHelper.GetLiveScoreboard(match)
	if err != nil || board.InningsStatus != "completed" || board.CompletionReason == nil || *board.CompletionReason != "manual" || board.LegalBalls != 7 || board.Wickets != 0 {
		t.Fatalf("manual end or undo not persistent: %+v, %v", board, err)
	}
	requestID(&ball)
	if _, err = dbHelper.RecordBallWithReceipt(ctx, ball); !errors.Is(err, dbHelper.ErrInningsNotOngoing) {
		t.Fatalf("closed innings accepted scoring: %v", err)
	}
	target := 21
	second, err := dbHelper.StartInnings(ctx, models.StartInningsRequest{MatchID: match, InningsNo: 2, BattingTeamID: teamB, BowlingTeamID: teamA, TargetRuns: &target})
	if err != nil {
		t.Fatal(err)
	}
	chase := models.RecordBallRequest{InningsID: second, OverNumber: 0, BallNumber: 1, StrikerID: b, NonStrikerID: &d, BowlerID: a, RunsFromBat: 1, IsLegalBall: true, BoundaryRuns: &zero}
	submit(chase)
	bowled := "bowled"
	chase.BallNumber, chase.RunsFromBat, chase.StrikerID, chase.NonStrikerID = 2, 0, d, &b
	chase.IsWicket, chase.WicketType, chase.OutPlayerID = true, &bowled, &d
	submit(chase)
	playerMatches, err := dbHelper.GetPlayerMatches(ctx, a, 10, 0)
	if err != nil || len(playerMatches) != 1 {
		t.Fatalf("could not load player dismissal breakdown: %v", err)
	}
	var dismissals map[string]int
	if err := json.Unmarshal(playerMatches[0].RecordedBowlingDismissals, &dismissals); err != nil || len(dismissals) != 1 || dismissals[bowled] != 1 {
		t.Fatalf("incorrect credited dismissal breakdown: %v", dismissals)
	}
	score, err = dbHelper.MatchAnalytics(ctx, match)
	if err != nil || len(score) != 2 || score[1].Coverage != "complete" || score[1].Points[0].RequiredRate == nil || score[0].Points[0].RequiredRate != nil {
		t.Fatalf("chase analytics unavailable: %+v, %v", score, err)
	}
	page, err := dbHelper.MatchDeliveryPage(ctx, match, innings, nil, 2)
	if err != nil || len(page.Deliveries) != 2 || page.NextBefore == nil {
		t.Fatalf("delivery page boundary: %v", err)
	}
	older, err := dbHelper.MatchDeliveryPage(ctx, match, innings, page.NextBefore, 2)
	if err != nil || len(older.Deliveries) != 2 || older.Deliveries[0].Sequence >= page.Deliveries[1].Sequence {
		t.Fatal("delivery cursor duplicated ordering")
	}
	legacy, err := dbHelper.MatchAnalytics(ctx, legacyMatch)
	if err != nil || len(legacy) != 1 || legacy[0].Coverage != "partial" || len(legacy[0].Points) != 1 || legacy[0].Points[0].ID != legacyBall {
		t.Fatalf("version 9 historical balls did not survive: %+v, %v", legacy, err)
	}
	router := NewRuntimeServer(nil)
	attempt := httptest.NewRecorder()
	body, err := json.Marshal(chase)
	if err != nil {
		t.Fatal(err)
	}
	router.ServeHTTP(attempt, request(http.MethodPost, "/v1/scoring/ball", string(body), ""))
	if attempt.Code != http.StatusUnauthorized {
		t.Fatalf("unprotected scoring: %d", attempt.Code)
	}
	public := httptest.NewRecorder()
	router.ServeHTTP(public, request(http.MethodGet, "/v1/scoring/deliveries/"+match+"?innings_id="+innings, "", ""))
	if public.Code != http.StatusOK {
		t.Fatalf("public commentary: %d", public.Code)
	}
	var response models.DeliveryPage
	if err = json.Unmarshal(public.Body.Bytes(), &response); err != nil || len(response.Deliveries) == 0 {
		t.Fatalf("commentary response: %v", err)
	}
	for key := range map[string]bool{"phone_no": true, "email": true, "user_id": true, "payload_hash": true} {
		var raw map[string]json.RawMessage
		data, _ := json.Marshal(response.Deliveries[0])
		_ = json.Unmarshal(data, &raw)
		if _, ok := raw[key]; ok {
			t.Fatalf("private field %s in commentary", key)
		}
	}
}

func mustGet(t *testing.T, db *sqlx.DB, dest any, statement string, args ...any) {
	t.Helper()
	if err := db.Get(dest, statement, args...); err != nil {
		t.Fatal(err)
	}
}

func scoringFixture(t *testing.T, db *sqlx.DB, phonePrefix string) (match, a, b, c, teamA, teamB, d string) {
	t.Helper()
	var users [5]string
	var players [5]string
	for i := range users {
		mustGet(t, db, &users[i], `INSERT INTO users (name,phone_no,password)
   VALUES ('Synthetic Analytics Player', $1, 'integration-only') RETURNING id`, phonePrefix+string(rune('0'+i)))
		mustGet(t, db, &players[i], "INSERT INTO player_stats (user_id) VALUES($1) RETURNING id", users[i])
	}
	mustGet(t, db, &teamA, "INSERT INTO teams(name,created_by) VALUES('Synthetic Limeburn XI',$1) RETURNING id", users[0])
	mustGet(t, db, &teamB, "INSERT INTO teams(name,created_by) VALUES('Synthetic North End XI',$1) RETURNING id", users[0])
	mustGet(t, db, &match, `INSERT INTO matches(team_a_id,team_b_id,created_by,overs_limit,status,allow_solo_batting)
  VALUES($1,$2,$3,3,'ongoing',true) RETURNING id`, teamA, teamB, users[0])
	for i, player := range players {
		team := teamA
		if i == 1 || i == 3 {
			team = teamB
		}
		if _, err := db.Exec("INSERT INTO match_players(match_id,team_id,player_id) VALUES($1,$2,$3)", match, team, player); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO player_match_stats(match_id,team_id,player_id) VALUES($1,$2,$3)", match, team, player); err != nil {
			t.Fatal(err)
		}
	}
	return match, players[0], players[1], players[2], teamA, teamB, players[3]
}
