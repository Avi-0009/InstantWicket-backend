package dbHelper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/jmoiron/sqlx"
)

// Sentinel errors let handlers pick a status code without comparing error
// strings, which previously broke silently whenever a message was reworded.
var (
	ErrDeliveryRequestConflict = errors.New("request ID belongs to a different delivery")
	ErrInningsNotFound         = errors.New("innings not found")
	ErrInningsNotOngoing       = errors.New("innings is no longer ongoing")
	ErrInningsAllOut           = errors.New("innings closed: all batters are out")
	ErrNoBallsToUndo           = errors.New("no balls found to undo")
	ErrMatchNotOngoing         = errors.New("match is no longer ongoing")
	ErrStaleDelivery           = errors.New("delivery position changed; refresh the live score")
)

func RecordBall(c context.Context, input models.RecordBallRequest) error {
	_, err := RecordBallWithReceipt(c, input)
	return err
}

func RecordBallWithReceipt(c context.Context, input models.RecordBallRequest) (receipt models.DeliveryReceipt, transactionErr error) {
	transactionErr = database.WithTransaction(c, func(tx *sqlx.Tx) error {
		var matchStatus string
		err := tx.GetContext(c, &matchStatus, `SELECT m.status FROM matches m
			JOIN innings i ON i.match_id = m.id WHERE i.id = $1 FOR UPDATE OF m`, input.InningsID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInningsNotFound
		}
		if err != nil {
			return err
		}
		if input.RequestID != "" {
			canonical := input
			canonical.RequestID = ""
			encoded, err := json.Marshal(canonical)
			if err != nil {
				return err
			}
			digest := sha256.Sum256(encoded)
			result, err := tx.ExecContext(c, `INSERT INTO scoring_delivery_requests (request_id, innings_id, payload_hash)
       VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, input.RequestID, input.InningsID, digest[:])
			if err != nil {
				return err
			}
			inserted, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if inserted == 0 {
				var storedInn string
				var hash []byte
				err := tx.QueryRowxContext(c, `SELECT innings_id,payload_hash,delivery_id,delivery_seq,undone_at IS NOT NULL
       FROM scoring_delivery_requests WHERE request_id=$1`, input.RequestID).
					Scan(&storedInn, &hash, &receipt.ID, &receipt.Sequence, &receipt.Undone)
				if err != nil {
					return err
				}
				if storedInn != input.InningsID || !bytes.Equal(hash, digest[:]) {
					return ErrDeliveryRequestConflict
				}
				receipt.Replayed = true
				return nil
			}
		}
		if matchStatus != "ongoing" {
			return ErrMatchNotOngoing
		}

		var inningsData struct {
			OversLimit       int    `db:"overs_limit"`
			Target           *int   `db:"target_runs"`
			TotalRuns        int    `db:"total_runs"`
			Status           string `db:"status"`
			MatchID          string `db:"match_id"`
			BattingTeamID    string `db:"batting_team_id"`
			BowlingTeamID    string `db:"bowling_team_id"`
			TotalWickets     int    `db:"total_wickets"`
			AllowSoloBatting bool   `db:"allow_solo_batting"`
		}

		// FOR UPDATE serialises concurrent scorers on the same innings.
		err = tx.GetContext(c, &inningsData, `SELECT
    i.status, i.match_id, i.batting_team_id, i.bowling_team_id, i.total_wickets, COALESCE(m.allow_solo_batting,false) AS allow_solo_batting, i.target_runs, i.total_runs, m.overs_limit
	FROM innings i
	JOIN matches m ON m.id = i.match_id
	WHERE i.id = $1 FOR UPDATE OF i`, input.InningsID)
		if err != nil {
			// Previously unchecked: a missing innings left Status at "" and
			// surfaced as a confusing "no longer ongoing" error.
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInningsNotFound
			}
			return err
		}
		if inningsData.Status != "ongoing" {
			return ErrInningsNotOngoing
		}

		if err := ValidateBall(input); err != nil {
			return err
		}
		squad, err := getSquadEligibility(c, tx, inningsData.MatchID, inningsData.BattingTeamID, inningsData.BowlingTeamID)
		if err != nil {
			return err
		}
		if err = squad.validate(&input.StrikerID, input.NonStrikerID, &input.BowlerID, inningsData.AllowSoloBatting); err != nil {
			return err
		}
		activePlayers := len(squad.batters)
		if activePlayers > 1 && input.NonStrikerID == nil {
			return ErrInvalidAssignment
		}

		var currentMatchStats struct {
			LegalBalls       int     `db:"legal_balls"`
			PartnershipRuns  int     `db:"partnership_runs"`
			PartnershipBalls int     `db:"partnership_balls"`
			Striker          *string `db:"striker_id"`
			Partner          *string `db:"non_striker_id"`
			Bowler           *string `db:"bowler_id"`
			LatestSequence   int64   `db:"latest_sequence"`
			LatestOver       *int    `db:"latest_over"`
			LatestBowler     *string `db:"latest_bowler"`
			FreeHit          bool    `db:"free_hit"`
		}
		err = tx.GetContext(c, &currentMatchStats, `SELECT l.legal_balls,l.partnership_runs,l.partnership_balls,l.striker_id,l.non_striker_id,l.bowler_id,
    COALESCE(latest.delivery_seq,0) AS latest_sequence,latest.over_number AS latest_over,latest.bowler_id AS latest_bowler,
    COALESCE(CASE WHEN latest.extra_type='no_ball' THEN true WHEN latest.is_legal_ball THEN false ELSE latest.recorded_free_hit END,false) AS free_hit
    FROM live_match_stats l
    LEFT JOIN LATERAL (SELECT delivery_seq,over_number,bowler_id,extra_type,is_legal_ball,recorded_free_hit
         FROM balls WHERE innings_id=l.innings_id ORDER BY delivery_seq DESC LIMIT 1) latest ON true
    WHERE l.match_id=$1 AND l.innings_id=$2`, inningsData.MatchID, input.InningsID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInningsNotOngoing
		}
		if err != nil {
			return err
		}
		if currentMatchStats.LegalBalls >= inningsData.OversLimit*6 || (inningsData.Target != nil && inningsData.TotalRuns >= *inningsData.Target) {
			return ErrInningsNotOngoing
		}
		if input.OverNumber != currentMatchStats.LegalBalls/6 || input.BallNumber != currentMatchStats.LegalBalls%6+1 ||
			(input.ExpectedDeliverySequence != nil && *input.ExpectedDeliverySequence != currentMatchStats.LatestSequence) {
			return ErrStaleDelivery
		}
		if !matchesAssigned(currentMatchStats.Striker, &input.StrikerID) || !matchesAssigned(currentMatchStats.Partner, input.NonStrikerID) {
			return ErrInvalidAssignment
		}
		if currentMatchStats.LatestOver == nil || *currentMatchStats.LatestOver == input.OverNumber {
			if !matchesAssigned(currentMatchStats.Bowler, &input.BowlerID) {
				return ErrInvalidAssignment
			}
		} else if samePlayer(currentMatchStats.LatestBowler, &input.BowlerID) {
			for id := range squad.bowlers {
				if id != input.BowlerID && id != input.StrikerID && !samePlayer(input.NonStrikerID, &id) {
					return ErrInvalidAssignment
				}
			}
		}
		if input.IsWicket {
			if !permitsDismissal(*input.WicketType, input.ExtraType, currentMatchStats.FreeHit) {
				return ErrDismissalRestricted
			}
			if *input.WicketType == "caught_and_bowled" {
				input.FielderID = &input.BowlerID
			}
			if input.FielderID != nil && (!squad.bowlers[*input.FielderID] || samePlayer(input.FielderID, &input.StrikerID) || samePlayer(input.FielderID, input.NonStrikerID)) {
				return ErrInvalidAssignment
			}
		}

		totalRunsOnBall := input.RunsFromBat + input.Extras
		if input.IsWicket && inningsData.Target != nil && inningsData.TotalRuns+totalRunsOnBall >= *inningsData.Target {
			return ErrWinningDeliveryWicket
		}
		creditedWicket := creditsBowler(input.IsWicket, input.WicketType)
		// Calculate exact partnership state at the end of this ball
		ballPartRuns := currentMatchStats.PartnershipRuns + totalRunsOnBall
		ballPartBalls := currentMatchStats.PartnershipBalls
		if input.IsLegalBall {
			ballPartBalls++
		}
		if input.IsWicket {
			ballPartRuns = 0
			ballPartBalls = 0
		}

		err = tx.QueryRowxContext(c, `
 INSERT INTO balls (
				innings_id, over_number, ball_number, is_legal_ball, 
				runs_from_bat, extras, extra_type, total_runs, is_wicket, wicket_type, 
				fielder_id, striker_id, non_striker_id, bowler_id, out_player_id,
				partnership_runs, partnership_balls, created_at, boundary_runs, recorded_free_hit, credited_bowler_wicket,
    score_after, wickets_after, legal_balls_after,no_ball_extra_type
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, clock_timestamp(), $18,
    COALESCE((SELECT CASE WHEN extra_type='no_ball' THEN true WHEN is_legal_ball THEN false ELSE recorded_free_hit END
       FROM balls WHERE innings_id=$1 ORDER BY delivery_seq DESC LIMIT 1),
       CASE WHEN NOT EXISTS (SELECT 1 FROM balls WHERE innings_id=$1) AND $2=0 AND $3=1
            AND (SELECT delivery_tracking FROM innings WHERE id=$1) THEN false END), $19, $20, $21, $22,$23
   ) RETURNING id,delivery_seq`,
			input.InningsID, input.OverNumber, input.BallNumber, input.IsLegalBall,
			input.RunsFromBat, input.Extras, input.ExtraType, totalRunsOnBall, input.IsWicket, input.WicketType,
			input.FielderID, input.StrikerID, input.NonStrikerID, input.BowlerID, input.OutPlayerID,
			ballPartRuns, ballPartBalls, input.BoundaryRuns, creditedWicket,
			inningsData.TotalRuns+totalRunsOnBall,
			inningsData.TotalWickets+deliveryIncrement(input.IsWicket),
			currentMatchStats.LegalBalls+deliveryIncrement(input.IsLegalBall), input.NoBallExtraType,
		).Scan(&receipt.ID, &receipt.Sequence)
		if err != nil {
			return err
		}
		if input.RequestID != "" {
			_, err = tx.ExecContext(c, `UPDATE scoring_delivery_requests SET delivery_id=$1,delivery_seq=$2 WHERE request_id=$3`,
				receipt.ID, receipt.Sequence, input.RequestID)
		}
		if err != nil {
			return err
		}

		// Update the recorded innings and lifecycle in the same transaction.
		legalBallIncrement := deliveryIncrement(input.IsLegalBall)

		wicketIncrement := deliveryIncrement(input.IsWicket)

		var endReason *string
		if inningsData.Target != nil && inningsData.TotalRuns+totalRunsOnBall >= *inningsData.Target {
			reason := "target_reached"
			endReason = &reason
		} else if currentMatchStats.LegalBalls+legalBallIncrement >= inningsData.OversLimit*6 {
			reason := "overs_limit"
			endReason = &reason
		} else if wicketIncrement > 0 && (activePlayers == 1 || (activePlayers == 2 && !inningsData.AllowSoloBatting)) {
			reason := "all_out"
			endReason = &reason
		}

		_, err = tx.Exec(`
   UPDATE innings
			SET total_runs = total_runs + $1,
			    total_wickets = total_wickets + $2,
			    total_extras = total_extras + $3,
			    legal_balls = legal_balls + $4,
     completion_reason = $6::text,
     status = CASE WHEN $6::text IS NOT NULL THEN 'completed' ELSE status END,
     completed_at = CASE WHEN $6::text IS NOT NULL THEN clock_timestamp() ELSE completed_at END,
			    updated_at = CURRENT_TIMESTAMP
			WHERE id = $5`,
			totalRunsOnBall, wicketIncrement, input.Extras, legalBallIncrement, input.InningsID, endReason,
		)
		if err != nil {
			return err
		}

		swappedForRuns := runsAcrossEnds(input)%2 != 0

		// check if the over is completed
		isOverComplete := false
		if input.IsLegalBall {
			isOverComplete = (currentMatchStats.LegalBalls+1)%6 == 0
		}

		// check for the next striker and non-striker
		// we convert StrikerID to a pointer by using the '&' address operator
		nextStrikerID := &input.StrikerID
		nextNonStrikerID := input.NonStrikerID

		// swap if they ran odd runs OR the over ended, but NOT both(XOR logic)
		// only rotate the strike if there is actually a non-striker! (Ignores Solo Batting)
		if nextNonStrikerID != nil {
			if swappedForRuns != isOverComplete {
				temp := nextStrikerID
				nextStrikerID = nextNonStrikerID
				nextNonStrikerID = temp
			}
		}

		// set the out player to nil so the frontend knows they are gone
		if input.IsWicket && input.OutPlayerID != nil {
			if nextStrikerID != nil && *nextStrikerID == *input.OutPlayerID {
				nextStrikerID = nil
			}
			if nextNonStrikerID != nil && *nextNonStrikerID == *input.OutPlayerID {
				nextNonStrikerID = nil
			}
		}

		if inningsData.AllowSoloBatting && activePlayers-wicketIncrement == 1 && nextStrikerID == nil {
			nextStrikerID, nextNonStrikerID = nextNonStrikerID, nil
		}
		// updating live match stats here
		_, err = tx.Exec(`
			UPDATE live_match_stats 
			SET current_score = current_score + $1,
			    wickets = wickets + $2,
			    legal_balls = legal_balls + $3,
			    current_over = (legal_balls + $3) / 6,
			    striker_id = $4,
			    non_striker_id = $5,
			    bowler_id = $6,
			    batting_team_id = $7,
			    bowling_team_id = $8,
			    partnership_runs = CASE WHEN $2 > 0 THEN 0 ELSE partnership_runs + $1 END,
			    partnership_balls = CASE WHEN $2 > 0 THEN 0 ELSE partnership_balls + $3 END,
			    last_updated = CURRENT_TIMESTAMP
			WHERE match_id = $9`,
			totalRunsOnBall, wicketIncrement, legalBallIncrement,
			nextStrikerID, nextNonStrikerID, input.BowlerID, inningsData.BattingTeamID, inningsData.BowlingTeamID, inningsData.MatchID,
		)
		if err != nil {
			return err
		}

		// updating batsmam's stats here
		ballsFacedIncrement := 0
		if input.IsLegalBall {
			ballsFacedIncrement = 1 // Only count as ball faced if it's a legal delivery (Standard, Bye, Leg Bye)
		}

		fours, sixes := 0, 0
		boundary := input.RunsFromBat // Legacy scorecard behavior when no classification was sent.
		if input.BoundaryRuns != nil {
			boundary = *input.BoundaryRuns
		}
		if boundary == 4 {
			fours = 1
		}
		if boundary == 6 {
			sixes = 1
		}

		_, err = tx.Exec(`
			UPDATE player_match_stats 
			SET runs_scored = runs_scored + $1,
			    balls_played = balls_played + $2,
			    fours = fours + $3,
			    sixes = sixes + $4,
			    updated_at = CURRENT_TIMESTAMP
			WHERE match_id = $5 AND team_id = $6 AND player_id = $7`,
			input.RunsFromBat, ballsFacedIncrement, fours, sixes, inningsData.MatchID, inningsData.BattingTeamID, input.StrikerID,
		)
		if err != nil {
			return err
		}

		// updating boller's stats here
		runsConceded := totalRunsOnBall
		if input.NoBallExtraType != nil {
			runsConceded = 1
		}
		if input.ExtraType != nil && (*input.ExtraType == "bye" || *input.ExtraType == "leg_bye") {
			runsConceded = 0
		}

		bowlerWickets := 0
		if creditedWicket {
			bowlerWickets = 1 // got wicket here
		}

		wides, noBalls := 0, 0
		if input.ExtraType != nil && *input.ExtraType == "wide" {
			wides = 1
		}
		if input.ExtraType != nil && *input.ExtraType == "no_ball" {
			noBalls = 1
		}

		_, err = tx.Exec(`
			UPDATE player_match_stats 
			SET runs_conceded = runs_conceded + $1,
			    balls_bowled = balls_bowled + $2,
			    wickets_taken = wickets_taken + $3,
			    wides = wides + $4,
			    no_balls = no_balls + $5
			WHERE match_id = $6 AND team_id = $7 AND player_id = $8`,
			runsConceded, legalBallIncrement, bowlerWickets, wides, noBalls, inningsData.MatchID, inningsData.BowlingTeamID, input.BowlerID,
		)
		if err != nil {
			return err
		}

		if input.IsWicket && input.OutPlayerID != nil {
			_, err = tx.Exec(`
		UPDATE player_match_stats 
		SET is_out = true, updated_at = CURRENT_TIMESTAMP
		WHERE match_id = $1 AND player_id = $2 AND team_id = $3`,
				inningsData.MatchID, *input.OutPlayerID, inningsData.BattingTeamID,
			)
			if err != nil {
				return err
			}
		}

		// updaing fielders stats here
		if input.IsWicket && input.FielderID != nil {
			catches, runouts, stumpings := 0, 0, 0

			switch *input.WicketType {
			case "caught", "caught_and_bowled":
				catches = 1
			case "run_out":
				runouts = 1
			case "stumped":
				stumpings = 1
			}

			_, err = tx.Exec(`
				UPDATE player_match_stats 
				SET catches = catches + $1,
				    runouts = runouts + $2,
				    stumpings = stumpings + $3,
				    updated_at = CURRENT_TIMESTAMP
				WHERE match_id = $4 AND team_id = $5 AND player_id = $6`,
				catches, runouts, stumpings, inningsData.MatchID, inningsData.BowlingTeamID, *input.FielderID,
			)
			if err != nil {
				return err
			}
		}

		return nil
	})
	return receipt, transactionErr
}

// fetching the live scoreboard data with Player names using joins here

func GetLiveScoreboard(matchID string) (*models.LiveScoreboardResponse, error) {
	var board models.LiveScoreboardResponse

	query := `
		SELECT 
			lms.match_id, lms.innings_id, lms.batting_team_id, lms.bowling_team_id, lms.current_score, lms.wickets, lms.legal_balls, lms.required_runs, lms.partnership_runs, lms.partnership_balls,
			COALESCE(i.status, 'unknown') AS innings_status, i.innings_no, i.completion_reason,
      latest.id AS latest_delivery_id, latest.delivery_seq AS latest_delivery_seq,
      latest.boundary_runs AS latest_boundary, latest.is_wicket AS latest_wicket, latest.extra_type AS latest_extra_type,
      CASE WHEN latest.extra_type = 'no_ball' THEN true WHEN latest.is_legal_ball THEN false
        WHEN latest.id IS NULL AND i.delivery_tracking THEN false ELSE latest.recorded_free_hit END AS next_free_hit,
      (SELECT id FROM balls WHERE innings_id = lms.innings_id AND delivery_seq < latest.delivery_seq
       ORDER BY delivery_seq DESC LIMIT 1) AS previous_delivery_id,
      lms.striker_id,
			COALESCE(su.name, '') AS striker_name, COALESCE(spms.runs_scored, 0) AS striker_runs, COALESCE(spms.balls_played, 0) AS striker_balls,
			lms.non_striker_id,
			COALESCE(nsu.name, '') AS non_striker_name, COALESCE(nspms.runs_scored, 0) AS non_striker_runs, COALESCE(nspms.balls_played, 0) AS non_striker_balls,
			lms.bowler_id,
			COALESCE(bu.name, '') AS bowler_name, COALESCE(bpms.runs_conceded, 0) AS bowler_runs, COALESCE(bpms.wickets_taken, 0) AS bowler_wickets
		FROM live_match_stats lms
 JOIN innings i ON i.id = lms.innings_id
 LEFT JOIN LATERAL (SELECT * FROM balls WHERE innings_id = lms.innings_id ORDER BY delivery_seq DESC LIMIT 1) latest ON true
		LEFT JOIN player_stats sps ON lms.striker_id = sps.id
		LEFT JOIN users su ON sps.user_id = su.id
		LEFT JOIN player_match_stats spms ON lms.striker_id = spms.player_id AND lms.match_id = spms.match_id AND lms.batting_team_id = spms.team_id
		LEFT JOIN player_stats nsps ON lms.non_striker_id = nsps.id
		LEFT JOIN users nsu ON nsps.user_id = nsu.id
		LEFT JOIN player_match_stats nspms ON lms.non_striker_id = nspms.player_id AND lms.match_id = nspms.match_id AND lms.batting_team_id = nspms.team_id
		LEFT JOIN player_stats bps ON lms.bowler_id = bps.id
		LEFT JOIN users bu ON bps.user_id = bu.id
		LEFT JOIN player_match_stats bpms ON lms.bowler_id = bpms.player_id AND lms.match_id = bpms.match_id AND lms.bowling_team_id = bpms.team_id
		WHERE lms.match_id = $1
	`

	err := database.DB.Get(&board, query, matchID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}

	// fetch the last 15 balls
	if board.InningsID != "" {
		var rawBalls []struct {
			RunsFromBat int     `db:"runs_from_bat"`
			Extras      int     `db:"extras"`
			ExtraType   *string `db:"extra_type"`
			IsWicket    bool    `db:"is_wicket"`
		}

		// Query the last 15 balls for this innings
		ballQuery := `
			SELECT runs_from_bat, extras, extra_type, is_wicket
			FROM balls
			WHERE innings_id = $1
			ORDER BY delivery_seq DESC
			LIMIT 15
		`
		err := database.DB.Select(&rawBalls, ballQuery, board.InningsID)
		if err != nil {
			return nil, err
		}

		// Reverse the loop so the oldest ball is on the left and newest is on the right
		board.RecentBalls = make([]string, 0, len(rawBalls))
		for i := len(rawBalls) - 1; i >= 0; i-- {
			b := rawBalls[i]
			outcome := ""

			// Helper to calculate total No Ball runs
			totalNB := b.RunsFromBat + b.Extras

			// handles wicket with run and extras with run
			if b.IsWicket {
				if b.ExtraType != nil && *b.ExtraType == "no_ball" {
					if totalNB == 1 {
						outcome = "NB W"
					} else {
						outcome = fmt.Sprintf("%dNB W", totalNB)
					}
				} else if b.ExtraType != nil && *b.ExtraType == "wide" {
					if b.Extras == 1 {
						outcome = "WD W"
					} else {
						outcome = fmt.Sprintf("%dWD W", b.Extras)
					}
				} else if b.ExtraType != nil && *b.ExtraType == "bye" {
					outcome = fmt.Sprintf("%dB W", b.Extras)
				} else if b.ExtraType != nil && *b.ExtraType == "leg_bye" {
					outcome = fmt.Sprintf("%dLB W", b.Extras)
				} else {
					// Handles Runouts with physical runs (Outputs 1W, 2W, 3W)
					if b.RunsFromBat > 0 {
						outcome = fmt.Sprintf("%dW", b.RunsFromBat)
					} else {
						outcome = "W"
					}
				}
			} else {
				// Normal deliveries (No Wicket)
				if b.ExtraType != nil && *b.ExtraType == "wide" {
					if b.Extras == 1 {
						outcome = "WD"
					} else {
						outcome = fmt.Sprintf("%dWD", b.Extras)
					}
				} else if b.ExtraType != nil && *b.ExtraType == "no_ball" {
					if totalNB == 1 {
						outcome = "NB"
					} else {
						outcome = fmt.Sprintf("%dNB", totalNB)
					}
				} else if b.ExtraType != nil && *b.ExtraType == "bye" {
					outcome = fmt.Sprintf("%dB", b.Extras)
				} else if b.ExtraType != nil && *b.ExtraType == "leg_bye" {
					outcome = fmt.Sprintf("%dLB", b.Extras)
				} else {
					outcome = fmt.Sprintf("%d", b.RunsFromBat)
				}
			}

			board.RecentBalls = append(board.RecentBalls, outcome)
		}
	}

	return &board, nil
}

func StartInnings(c context.Context, req models.StartInningsRequest) (string, error) {
	var inningsID string
	err := database.WithTransaction(c, func(tx *sqlx.Tx) error {
		var match struct {
			Status       string  `db:"status"`
			TeamA        string  `db:"team_a_id"`
			TeamB        string  `db:"team_b_id"`
			Limit        int     `db:"overs_limit"`
			Solo         bool    `db:"allow_solo_batting"`
			TossWinner   *string `db:"toss_winner_team_id"`
			TossDecision *string `db:"toss_decision"`
		}
		err := tx.GetContext(c, &match, `SELECT status,team_a_id,team_b_id,overs_limit,toss_winner_team_id,toss_decision,COALESCE(allow_solo_batting,false) AS allow_solo_batting
    FROM matches WHERE id=$1 FOR UPDATE`, req.MatchID)
		if err != nil {
			return err
		}
		if match.Status != "ongoing" {
			return ErrMatchNotOngoing
		}
		// safely convert Go pointers to untyped nil for the SQL driver
		safeString := func(s *string) interface{} {
			if s == nil {
				return nil
			}
			return *s
		}
		safeInt := func(i *int) interface{} {
			if i == nil {
				return nil
			}
			return *i
		}

		var prior struct {
			No      int    `db:"innings_no"`
			Batting string `db:"batting_team_id"`
			Bowling string `db:"bowling_team_id"`
			Status  string `db:"status"`
			Score   int    `db:"total_runs"`
			Legal   int    `db:"legal_balls"`
			Wickets int    `db:"total_wickets"`
		}
		err = tx.GetContext(c, &prior, `SELECT innings_no,batting_team_id,bowling_team_id,COALESCE(status,'unknown') AS status,
   COALESCE(total_runs,0) AS total_runs,COALESCE(legal_balls,0) AS legal_balls,COALESCE(total_wickets,0) AS total_wickets FROM innings
     WHERE match_id = $1 ORDER BY innings_no DESC, id LIMIT 1`, req.MatchID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		validTeams := (req.BattingTeamID == match.TeamA && req.BowlingTeamID == match.TeamB) ||
			(req.BattingTeamID == match.TeamB && req.BowlingTeamID == match.TeamA)
		if req.InningsNo != prior.No+1 || req.InningsNo > 2 || !validTeams ||
			(prior.No > 0 && (prior.Batting != req.BowlingTeamID || prior.Bowling != req.BattingTeamID)) {
			return ErrInningsNotOngoing
		}
		if prior.No == 0 {
			if req.TargetRuns != nil {
				return ErrInningsNotOngoing
			}
			if match.TossWinner != nil && match.TossDecision != nil {
				batsFirst := samePlayer(match.TossWinner, &req.BattingTeamID)
				if batsFirst != (*match.TossDecision == "bat") {
					return ErrInningsNotOngoing
				}
			}
		}
		squad, err := getSquadEligibility(c, tx, req.MatchID, req.BattingTeamID, req.BowlingTeamID)
		if err != nil {
			return err
		}
		if err = squad.validate(req.StrikerID, req.NonStrikerID, req.BowlerID, match.Solo); err != nil {
			return err
		}
		if len(squad.bowlers) == 0 {
			return ErrInvalidAssignment
		}

		if prior.No > 0 {
			if prior.Status != "completed" && prior.Legal < match.Limit*6 {
				var active int
				err = tx.GetContext(c, &active, `SELECT count(*) FROM match_players WHERE match_id=$1 AND team_id=$2 AND NOT is_retired`, req.MatchID, prior.Batting)
				if err != nil {
					return err
				}
				if !match.Solo {
					active--
				}
				if active < 1 || prior.Wickets < active {
					return ErrInningsNotOngoing
				}
			}
			target := prior.Score + 1
			if req.TargetRuns != nil && *req.TargetRuns != target {
				return ErrInningsNotOngoing
			}
			req.TargetRuns = &target
			_, err = tx.ExecContext(c, `UPDATE innings SET status='completed', completion_reason='transition',
    completed_at=clock_timestamp(), updated_at=clock_timestamp() WHERE match_id=$1 AND status='ongoing'`, req.MatchID)
			if err != nil {
				return err
			}
		}

		err = tx.Get(&inningsID, `
				INSERT INTO innings(
				                    match_id, innings_no, batting_team_id, bowling_team_id, striker_id, non_striker_id, bowler_id, target_runs, status, delivery_tracking
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'ongoing', true)
				RETURNING id`,
			req.MatchID, req.InningsNo, req.BattingTeamID, req.BowlingTeamID, safeString(req.StrikerID), safeString(req.NonStrikerID), safeString(req.BowlerID), safeInt(req.TargetRuns),
		)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO live_match_stats(match_id, innings_id, batting_team_id, bowling_team_id,
    striker_id, non_striker_id, bowler_id, current_over, legal_balls, current_score, wickets, required_runs)
	VALUES ($1, $2, $3, $4, $5, $6, $7, 0, 0, 0, 0, $8)
	ON CONFLICT (match_id) DO UPDATE SET
	                          innings_id = EXCLUDED.innings_id,
	batting_team_id = EXCLUDED.batting_team_id,
	bowling_team_id = EXCLUDED.bowling_team_id,
	                          striker_id = EXCLUDED.striker_id,
	  					  non_striker_id = EXCLUDED.non_striker_id,
	                          bowler_id = EXCLUDED.bowler_id,
	                          current_over = 0,
	                          legal_balls = 0,
	                          current_score = 0,
	                          wickets = 0,
	                          required_runs = EXCLUDED.required_runs,
 partnership_runs = 0,
 partnership_balls = 0,
	                          last_updated = CURRENT_TIMESTAMP
			`,
			req.MatchID, inningsID, req.BattingTeamID, req.BowlingTeamID, safeString(req.StrikerID), safeString(req.NonStrikerID), safeString(req.BowlerID), safeInt(req.TargetRuns))
		return err
	})
	return inningsID, err
}

func CompleteInnings(c context.Context, inningsID string) error {
	return database.WithTransaction(c, func(tx *sqlx.Tx) error {
		var status string
		err := tx.GetContext(c, &status, `SELECT m.status FROM matches m
     JOIN innings i ON i.match_id=m.id WHERE i.id=$1 FOR UPDATE OF m`, inningsID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInningsNotFound
		}
		if err != nil {
			return err
		}
		if status != "ongoing" {
			return ErrMatchNotOngoing
		}
		_, err = tx.ExecContext(c, `UPDATE innings SET status='completed', completion_reason='manual',
     completed_at=clock_timestamp(), updated_at=clock_timestamp()
     WHERE id=$1 AND status='ongoing' AND id IN (SELECT innings_id FROM live_match_stats)`, inningsID)
		return err
	})
}

const battingAppearancesSQL = `appearances AS (
 SELECT DISTINCT i.batting_team_id AS team_id,p.player_id
 FROM innings i JOIN balls b ON i.id=b.innings_id
 CROSS JOIN LATERAL (VALUES (b.striker_id),(b.non_striker_id)) p(player_id)
 WHERE i.match_id=$1 AND p.player_id IS NOT NULL
 UNION
 SELECT i.batting_team_id,e.player_id FROM scoring_retirement_events e
 JOIN innings i ON i.id=e.innings_id WHERE i.match_id=$1 AND e.is_retired
)`

func GetMatchScorecard(matchID string) ([]models.PlayerScorecard, error) {
	var scorecard []models.PlayerScorecard
	query := `WITH ` + battingAppearancesSQL + `
		SELECT 
			pms.team_id, pms.player_id, COALESCE(u.name, 'Unknown') AS player_name,			
			COALESCE(pms.runs_scored, 0) AS runs_scored,
			COALESCE(pms.balls_played, 0) AS balls_played,
			COALESCE(pms.fours, 0) AS fours, 
			COALESCE(pms.sixes, 0) AS sixes, 
			COALESCE(pms.is_out,false) AS is_out,
			CASE 
				WHEN pms.is_out = true THEN 'Out'
 WHEN COALESCE(mp.is_retired,false) THEN 'Retired hurt'
				WHEN (lms.striker_id = pms.player_id OR lms.non_striker_id = pms.player_id) AND lms.batting_team_id = pms.team_id THEN 
					CASE WHEN m.status = 'ongoing' AND i.status='ongoing' THEN 'Batting' ELSE 'Not out' END
				WHEN pms.balls_played > 0 OR pms.runs_scored > 0 OR appearances.player_id IS NOT NULL THEN 'Not out'
				WHEN m.status IN ('completed','abandoned') THEN 'Did not bat'
				ELSE 'Yet to bat'
			END AS batting_status,
			COALESCE(pms.runs_conceded, 0) AS runs_conceded,
			COALESCE(pms.wickets_taken, 0) AS wickets_taken,
			COALESCE(pms.balls_bowled, 0) AS balls_bowled,
			COALESCE(mc.calculated_maidens, 0) AS maidens,
			COALESCE(pms.wides, 0) AS wides,
			COALESCE(pms.no_balls, 0) AS no_balls,			
			COALESCE(pms.catches, 0) AS catches,
			COALESCE(pms.runouts, 0) AS runouts,
			COALESCE(pms.stumpings, 0) AS stumpings
		FROM player_match_stats pms
		JOIN player_stats ps ON pms.player_id = ps.id
		JOIN users u ON ps.user_id = u.id
		JOIN matches m ON m.id = pms.match_id
		LEFT JOIN live_match_stats lms ON lms.match_id = pms.match_id
    LEFT JOIN innings i ON i.id=lms.innings_id
    LEFT JOIN match_players mp ON (mp.match_id,mp.team_id,mp.player_id)=(pms.match_id,pms.team_id,pms.player_id)
    LEFT JOIN appearances ON appearances.team_id=pms.team_id AND appearances.player_id=pms.player_id
		LEFT JOIN (
			SELECT bowler_id, bowling_team_id, COUNT(*) as calculated_maidens
			FROM (
				SELECT b.bowler_id, b.innings_id, i.bowling_team_id, b.over_number
				FROM balls b
				JOIN innings i ON i.id = b.innings_id
				WHERE i.match_id = $1
				GROUP BY b.bowler_id, b.innings_id, i.bowling_team_id, b.over_number
				HAVING SUM(CASE WHEN b.extra_type IN ('bye','leg_bye') THEN b.runs_from_bat WHEN b.no_ball_extra_type IS NOT NULL THEN 1 ELSE b.total_runs END) = 0
     AND SUM(CASE WHEN b.is_legal_ball THEN 1 ELSE 0 END) = 6
			) AS valid_overs
			GROUP BY bowler_id,bowling_team_id
		) mc ON mc.bowler_id = pms.player_id AND mc.bowling_team_id=pms.team_id
		WHERE pms.match_id = $1
	`

	err := database.DB.Select(&scorecard, query, matchID)
	if scorecard == nil {
		scorecard = []models.PlayerScorecard{}
	}
	return scorecard, err
}

func CompleteMatch(c context.Context, matchID string, input models.FinishMatchRequest) error {
	return database.WithTransaction(c, func(tx *sqlx.Tx) error {
		rollup, err := storeMatchResult(c, tx, matchID, input)
		if err != nil || !rollup {
			return err
		}

		// Sync maidens before updating career stats
		_, err = tx.Exec(`
			WITH MaidenCounts AS (
				SELECT bowler_id, bowling_team_id, COUNT(*) as maidens
				FROM (
					SELECT b.bowler_id, b.innings_id, i.bowling_team_id, b.over_number,
						   SUM(CASE WHEN b.extra_type IN ('bye','leg_bye') THEN b.runs_from_bat ELSE b.total_runs END) AS over_runs,
						   SUM(CASE WHEN b.is_legal_ball THEN 1 ELSE 0 END) as legal_balls
					FROM balls b
					JOIN innings i ON i.id = b.innings_id
					WHERE i.match_id = $1
					GROUP BY b.bowler_id, b.innings_id, i.bowling_team_id, b.over_number
				) over_stats
				WHERE over_runs = 0 AND legal_balls = 6
				GROUP BY bowler_id, bowling_team_id
			)
			UPDATE player_match_stats pms
			SET maiden_overs = COALESCE(mc.maidens, 0)
			FROM MaidenCounts mc
			WHERE pms.player_id = mc.bowler_id AND pms.team_id = mc.bowling_team_id AND pms.match_id = $1
		`, matchID)
		if err != nil {
			return err
		}
		// feed all matchstats data to careerstats
		_, err = tx.Exec(`
			WITH `+battingAppearancesSQL+`, totals AS (
				SELECT player_id, COUNT(DISTINCT team_id) AS sided, (array_agg(team_id))[1] AS side, SUM(runs_scored) AS runs_scored, SUM(balls_played) AS balls_played,
					SUM(fours) AS fours, SUM(sixes) AS sixes, MAX(runs_scored) AS highest_score,
					COUNT(*) FILTER (WHERE balls_played > 0 OR runs_scored > 0 OR is_out OR entered) AS innings_batted,
					COUNT(*) FILTER (WHERE NOT is_out AND (balls_played > 0 OR runs_scored > 0 OR entered)) AS not_outs,
					COUNT(*) FILTER (WHERE is_out AND runs_scored = 0) AS ducks,
					COUNT(*) FILTER (WHERE is_out AND runs_scored = 0 AND balls_played = 1) AS golden_ducks,
					COUNT(*) FILTER (WHERE runs_scored >= 30 AND runs_scored < 50) AS thirties,
					COUNT(*) FILTER (WHERE runs_scored >= 50 AND runs_scored < 100) AS fifties,
					COUNT(*) FILTER (WHERE runs_scored >= 100) AS hundreds,
					SUM(wickets_taken) AS wickets_taken, SUM(runs_conceded) AS runs_conceded,
					SUM(balls_bowled) AS balls_bowled, SUM(maiden_overs) AS maiden_overs,
					SUM(wides) AS wides, SUM(no_balls) AS no_balls,
					COUNT(*) FILTER (WHERE balls_bowled > 0 OR wides > 0 OR no_balls > 0) AS innings_bowled,
					MAX(wickets_taken) FILTER (WHERE balls_bowled > 0 OR wickets_taken > 0 OR runs_conceded > 0) AS best_wickets,
     (array_agg(runs_conceded ORDER BY wickets_taken DESC, runs_conceded ASC)
       FILTER (WHERE balls_bowled > 0 OR wickets_taken > 0 OR runs_conceded > 0))[1] AS best_runs,
					SUM(catches) AS catches, SUM(runouts) AS runouts, SUM(stumpings) AS stumpings
				FROM (SELECT p.*, (a.player_id IS NOT NULL) AS entered FROM player_match_stats p
     LEFT JOIN appearances a ON a.player_id=p.player_id AND a.team_id=p.team_id WHERE p.match_id=$1) figures
   GROUP BY player_id
			)
			UPDATE player_stats ps
			SET 
				career_matches = ps.career_matches + 1,
 career_matches_won=ps.career_matches_won + CASE WHEN pms.sided=1 AND m.winner_team_id=pms.side THEN 1 ELSE 0 END,
 career_matches_lost=ps.career_matches_lost + CASE WHEN pms.sided=1 AND m.winner_team_id<>pms.side THEN 1 ELSE 0 END,
 career_mvps=ps.career_mvps + CASE WHEN m.man_of_match=ps.id THEN 1 ELSE 0 END,
				-- bat
				career_innings_batted = ps.career_innings_batted + pms.innings_batted,
				career_runs = ps.career_runs + pms.runs_scored,
				career_balls_faced = ps.career_balls_faced + pms.balls_played,
				career_fours = ps.career_fours + pms.fours,
				career_sixes = ps.career_sixes + pms.sixes,				
				-- scoreMilestone
				career_thirties = ps.career_thirties + pms.thirties,
				career_fifties = ps.career_fifties + pms.fifties,
				career_hundreds = ps.career_hundreds + pms.hundreds,
				-- ducks & notOut
				career_not_outs = ps.career_not_outs + pms.not_outs,
				career_ducks = ps.career_ducks + pms.ducks,
				career_golden_ducks = ps.career_golden_ducks + pms.golden_ducks,
				-- highscore
				career_highest_score = GREATEST(ps.career_highest_score, pms.highest_score),
				-- ball
				career_innings_bowled = ps.career_innings_bowled + pms.innings_bowled,
				career_wickets = ps.career_wickets + pms.wickets_taken,
				career_runs_conceded = ps.career_runs_conceded + pms.runs_conceded,
				career_balls_bowled = ps.career_balls_bowled + pms.balls_bowled,
				career_maiden_overs = ps.career_maiden_overs + pms.maiden_overs,
				career_wides = ps.career_wides + pms.wides,
				career_no_balls = ps.career_no_balls + pms.no_balls,
				career_best_bowling_runs = CASE 
					WHEN pms.best_runs IS NULL THEN ps.career_best_bowling_runs
     WHEN (ps.career_balls_bowled = 0 AND ps.career_runs_conceded = 0 AND ps.career_wickets = 0)
       OR pms.best_wickets > ps.career_best_bowling_wickets THEN pms.best_runs
					WHEN pms.best_wickets = ps.career_best_bowling_wickets THEN LEAST(ps.career_best_bowling_runs, pms.best_runs)
					ELSE ps.career_best_bowling_runs 
				END,
				career_best_bowling_wickets = GREATEST(ps.career_best_bowling_wickets, pms.best_wickets),
				-- fielding
				career_catches = ps.career_catches + pms.catches,
				career_runouts = ps.career_runouts + pms.runouts,
				career_stumpings = ps.career_stumpings + pms.stumpings,
				-- calc strike rate and eco of player
				strike_rate = CASE 
				    WHEN (ps.career_balls_faced + pms.balls_played) > 0 
				    THEN ((ps.career_runs + pms.runs_scored)::DECIMAL / (ps.career_balls_faced + pms.balls_played)::DECIMAL) * 100 
				    ELSE 0 
				END,
				economy = CASE 
				    WHEN (ps.career_balls_bowled + pms.balls_bowled) > 0 
				    THEN ((ps.career_runs_conceded + pms.runs_conceded)::DECIMAL / ((ps.career_balls_bowled + pms.balls_bowled)::DECIMAL / 6.0))
				    ELSE 0 
				END
			FROM totals pms CROSS JOIN matches m
			WHERE ps.id=pms.player_id AND m.id=$1;
		`, matchID)
		return err
	})
}

func UndoLastBall(c context.Context, matchID string) error {
	return UndoExpectedBall(c, matchID, "")
}

// UndoExpectedBall checks the displayed delivery under the match write lock.
// Older clients do not send an ID and retain the existing last-ball behavior.
func UndoExpectedBall(c context.Context, matchID, expectedID string) error {
	return database.WithTransaction(c, func(tx *sqlx.Tx) error {
		var status string
		if err := tx.GetContext(c, &status, `SELECT status FROM matches WHERE id = $1 FOR UPDATE`, matchID); err != nil {
			return err
		}
		if status != "ongoing" {
			return ErrMatchNotOngoing
		}

		// fetch last ball
		var lastBall struct {
			Boundary         sql.NullInt64  `db:"boundary_runs"`
			Credit           sql.NullBool   `db:"credited_bowler_wicket"`
			ID               string         `db:"id"`
			InningsID        string         `db:"innings_id"`
			BattingTeamID    string         `db:"batting_team_id"`
			BowlingTeamID    string         `db:"bowling_team_id"`
			StrikerID        sql.NullString `db:"striker_id"`
			NonStrikerID     sql.NullString `db:"non_striker_id"`
			BowlerID         sql.NullString `db:"bowler_id"`
			IsLegalBall      sql.NullBool   `db:"is_legal_ball"`
			RunsFromBat      sql.NullInt64  `db:"runs_from_bat"`
			Extras           sql.NullInt64  `db:"extras"`
			IsWicket         sql.NullBool   `db:"is_wicket"`
			ExtraType        sql.NullString `db:"extra_type"`
			NoBallExtraType  sql.NullString `db:"no_ball_extra_type"`
			WicketType       sql.NullString `db:"wicket_type"`
			OutPlayerID      sql.NullString `db:"out_player_id"`
			FielderID        sql.NullString `db:"fielder_id"`
			PartnershipRuns  sql.NullInt64  `db:"partnership_runs"`
			PartnershipBalls sql.NullInt64  `db:"partnership_balls"`
		}

		err := tx.Get(&lastBall, `
			SELECT
				b.id,
				b.innings_id,
				i.batting_team_id,
				i.bowling_team_id,
				b.striker_id,
				b.non_striker_id,
				b.bowler_id,
				b.is_legal_ball,
				b.runs_from_bat,
				b.extras,
				b.is_wicket,
				b.extra_type,b.no_ball_extra_type,
				b.wicket_type,
				b.out_player_id,
				b.fielder_id,
				b.boundary_runs,
    b.credited_bowler_wicket,
    b.partnership_runs,
				b.partnership_balls 
			FROM balls b
			JOIN innings i ON i.id = b.innings_id
			JOIN live_match_stats lms ON lms.match_id = i.match_id AND lms.innings_id = i.id
			WHERE i.match_id = $1
			ORDER BY b.delivery_seq DESC
			LIMIT 1
		`, matchID)

		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				if expectedID != "" {
					return ErrStaleDelivery
				}
				return ErrNoBallsToUndo
			}
			return err
		}
		if expectedID != "" && lastBall.ID != expectedID {
			return ErrStaleDelivery
		}

		var retirementAfterDelivery bool
		if err := tx.GetContext(c, &retirementAfterDelivery, `SELECT EXISTS(
    SELECT 1 FROM scoring_retirement_events e JOIN balls b ON b.id=$1 WHERE e.innings_id=b.innings_id AND e.created_at>b.created_at)`, lastBall.ID); err != nil {
			return err
		}
		if retirementAfterDelivery {
			return ErrRetirementUndo
		}

		// fetch last ball for partnershp
		var prevBall struct {
			Boundary         sql.NullInt64 `db:"boundary_runs"`
			Credit           sql.NullBool  `db:"credited_bowler_wicket"`
			PartnershipRuns  sql.NullInt64 `db:"partnership_runs"`
			PartnershipBalls sql.NullInt64 `db:"partnership_balls"`
		}

		err = tx.Get(&prevBall, `
			SELECT b.partnership_runs, b.partnership_balls
			FROM balls b
			JOIN innings i ON i.id = b.innings_id
			WHERE i.match_id = $1
			  AND b.innings_id = $2
			  AND b.id != $3
			ORDER BY b.delivery_seq DESC
			LIMIT 1
		`, matchID, lastBall.InningsID, lastBall.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		hasPrevBall := err == nil

		// del the last ball
		_, err = tx.ExecContext(c, `INSERT INTO scoring_delivery_undos (delivery_id, innings_id, delivery_seq, delivery)
    SELECT id, innings_id, delivery_seq, to_jsonb(balls) FROM balls WHERE id=$1`, lastBall.ID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(c, `UPDATE scoring_delivery_requests SET undone_at=clock_timestamp() WHERE delivery_id=$1`, lastBall.ID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(c, "DELETE FROM balls WHERE id = $1", lastBall.ID)
		if err != nil {
			return err
		}

		// extract values
		isLegal := true
		if lastBall.IsLegalBall.Valid {
			isLegal = lastBall.IsLegalBall.Bool
		}
		runsBat := 0
		if lastBall.RunsFromBat.Valid {
			runsBat = int(lastBall.RunsFromBat.Int64)
		}
		ext := 0
		if lastBall.Extras.Valid {
			ext = int(lastBall.Extras.Int64)
		}
		isWkt := false
		if lastBall.IsWicket.Valid {
			isWkt = lastBall.IsWicket.Bool
		}

		// rev player_match_stats for batter
		batterBalls := 0
		if isLegal {
			batterBalls = 1 // Only revert ball if it was a legal delivery
		}
		fours, sixes := 0, 0
		boundary := runsBat
		if lastBall.Boundary.Valid {
			boundary = int(lastBall.Boundary.Int64)
		}
		if boundary == 4 {
			fours = 1
		}
		if boundary == 6 {
			sixes = 1
		}

		if lastBall.StrikerID.Valid {
			_, err = tx.Exec(`
				UPDATE player_match_stats 
				SET runs_scored = GREATEST(runs_scored - $1, 0), balls_played = GREATEST(balls_played - $2, 0),
					fours = GREATEST(fours - $3, 0), sixes = GREATEST(sixes - $4, 0),
					updated_at = CURRENT_TIMESTAMP
				WHERE match_id = $5 AND player_id = $6 AND team_id = $7
			`, runsBat, batterBalls, fours, sixes, matchID, lastBall.StrikerID.String, lastBall.BattingTeamID)
			if err != nil {
				return err
			}
		}

		// rev player_match_stats for bowler
		bowlerBalls := 0
		if isLegal {
			bowlerBalls = 1
		}
		bowlerRuns := runsBat + ext
		if lastBall.NoBallExtraType.Valid {
			bowlerRuns = 1
		}
		if lastBall.ExtraType.Valid && (lastBall.ExtraType.String == "bye" || lastBall.ExtraType.String == "leg_bye") {
			bowlerRuns = 0
		}

		wides, noBalls := 0, 0
		if lastBall.ExtraType.Valid {
			if lastBall.ExtraType.String == "wide" {
				wides = 1
			}
			if lastBall.ExtraType.String == "no_ball" {
				noBalls = 1
			}
		}

		wickets := 0
		legacyCredit := isWkt && lastBall.WicketType.Valid && lastBall.WicketType.String != "run_out"
		if (lastBall.Credit.Valid && lastBall.Credit.Bool) || (!lastBall.Credit.Valid && legacyCredit) {
			wickets = 1
		}

		if lastBall.BowlerID.Valid {
			_, err = tx.Exec(`
				UPDATE player_match_stats 
				SET runs_conceded = GREATEST(runs_conceded - $1, 0), balls_bowled = GREATEST(balls_bowled - $2, 0),
					wides = GREATEST(wides - $3, 0), no_balls = GREATEST(no_balls - $4, 0), wickets_taken = GREATEST(wickets_taken - $5, 0)
				WHERE match_id = $6 AND player_id = $7 AND team_id = $8
			`, bowlerRuns, bowlerBalls, wides, noBalls, wickets, matchID, lastBall.BowlerID.String, lastBall.BowlingTeamID)
			if err != nil {
				return err
			}
		}
		// rev player_match_stats for fielder
		if isWkt && lastBall.FielderID.Valid && lastBall.WicketType.Valid {
			catches, runouts, stumpings := 0, 0, 0
			if lastBall.WicketType.String == "caught" || lastBall.WicketType.String == "caught_and_bowled" {
				catches = 1
			}
			if lastBall.WicketType.String == "run_out" {
				runouts = 1
			}
			if lastBall.WicketType.String == "stumped" {
				stumpings = 1
			}

			_, err = tx.Exec(`
				UPDATE player_match_stats 
				SET catches = GREATEST(catches - $1, 0), runouts = GREATEST(runouts - $2, 0), stumpings = GREATEST(stumpings - $3, 0),
					updated_at = CURRENT_TIMESTAMP
				WHERE match_id = $4 AND player_id = $5 AND team_id = $6
			`, catches, runouts, stumpings, matchID, lastBall.FielderID.String, lastBall.BowlingTeamID)
			if err != nil {
				return err
			}
		}

		// rev wick
		if isWkt && lastBall.OutPlayerID.Valid {
			_, err = tx.Exec(`
				UPDATE player_match_stats SET is_out = false, updated_at = CURRENT_TIMESTAMP
				WHERE match_id = $1 AND player_id = $2 AND team_id = $3
			`, matchID, lastBall.OutPlayerID.String, lastBall.BattingTeamID)
			if err != nil {
				return err
			}
		}

		// prep inning & match stat rev
		totalRuns := runsBat + ext
		legalBalls := 0
		if isLegal {
			legalBalls = 1
		}
		totalWickets := 0
		if isWkt {
			totalWickets = 1
		}

		// rev innings
		_, err = tx.Exec(`
			UPDATE innings
			SET 
				total_runs = GREATEST(total_runs - $1, 0),
				total_wickets = GREATEST(total_wickets - $2, 0),
				total_extras = GREATEST(total_extras - $3, 0),
				legal_balls = GREATEST(legal_balls - $4, 0),
    status = 'ongoing', completion_reason = NULL, completed_at = NULL,
				updated_at = CURRENT_TIMESTAMP
			WHERE id = $5
		`, totalRuns, totalWickets, ext, legalBalls, lastBall.InningsID)
		if err != nil {
			return err
		}

		// rev live_match_stats
		partRuns, partBalls := 0, 0
		if hasPrevBall {
			if prevBall.PartnershipRuns.Valid {
				partRuns = int(prevBall.PartnershipRuns.Int64)
			}
			if prevBall.PartnershipBalls.Valid {
				partBalls = int(prevBall.PartnershipBalls.Int64)
			}
		}

		// Prepare nullable pointers for the UPDATE
		var sID, nsID, bID interface{} = nil, nil, nil
		if lastBall.StrikerID.Valid {
			sID = lastBall.StrikerID.String
		}
		if lastBall.NonStrikerID.Valid {
			nsID = lastBall.NonStrikerID.String
		}
		if lastBall.BowlerID.Valid {
			bID = lastBall.BowlerID.String
		}

		_, err = tx.Exec(`
			UPDATE live_match_stats
			SET current_score = GREATEST(current_score - $1, 0), legal_balls = GREATEST(legal_balls - $2, 0), wickets = GREATEST(wickets - $3, 0),
			    current_over = GREATEST(legal_balls - $2, 0) / 6,
				striker_id = $4, non_striker_id = $5, bowler_id = $6, partnership_runs = $7, partnership_balls = $8,
				last_updated = CURRENT_TIMESTAMP
			WHERE match_id = $9 AND innings_id = $10
		`, totalRuns, legalBalls, totalWickets, sID, nsID, bID, partRuns, partBalls, matchID, lastBall.InningsID)
		if err != nil {
			return err
		}

		return nil
	})
}

func creditsBowler(wicket bool, dismissal *string) bool {
	if !wicket || dismissal == nil {
		return false
	}
	switch *dismissal {
	case "bowled", "caught", "caught_and_bowled", "lbw", "stumped", "hit_wicket":
		return true
	default:
		return false
	}
}

func deliveryIncrement(applies bool) int {
	if applies {
		return 1
	}
	return 0
}
