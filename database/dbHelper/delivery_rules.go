package dbHelper

import (
	"context"
	"errors"

	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/jmoiron/sqlx"
)

var ErrInvalidAssignment = errors.New("invalid or stale player assignment")
var ErrWinningDeliveryWicket = errors.New("record the winning runs without a dismissal")
var ErrDismissalRestricted = errors.New("dismissal is not permitted on a free hit or illegal delivery")

func ValidateBall(input models.RecordBallRequest) error {
	if input.RunsFromBat < 0 || input.RunsFromBat > 6 || input.Extras < 0 || input.Extras > 9 || input.OverNumber < 0 || input.BallNumber < 1 || input.BallNumber > 6 {
		return errors.New("invalid runs, extras or delivery position")
	}
	if input.StrikerID == "" || input.BowlerID == "" || input.StrikerID == input.BowlerID ||
		(input.NonStrikerID != nil && (*input.NonStrikerID == input.StrikerID || *input.NonStrikerID == input.BowlerID)) {
		return ErrInvalidAssignment
	}
	extra := ""
	if input.ExtraType != nil {
		extra = *input.ExtraType
	}
	switch extra {
	case "":
		if !input.IsLegalBall || input.Extras != 0 {
			return errors.New("ordinary deliveries must be legal and have no extras")
		}
	case "wide", "no_ball":
		if input.IsLegalBall || input.Extras < 1 || (extra == "wide" && input.RunsFromBat != 0) {
			return errors.New("invalid wide or no-ball runs")
		}
	case "bye", "leg_bye":
		if !input.IsLegalBall || input.Extras < 1 || input.RunsFromBat != 0 {
			return errors.New("invalid bye or leg-bye runs")
		}
	default:
		return errors.New("invalid extra type")
	}
	if input.NoBallExtraType != nil && (extra != "no_ball" || input.RunsFromBat != 0 || input.Extras < 2 ||
		(*input.NoBallExtraType != "bye" && *input.NoBallExtraType != "leg_bye")) {
		return errors.New("no-ball byes require runs not credited to the bat")
	}

	if input.BoundaryRuns != nil && *input.BoundaryRuns != 0 &&
		((*input.BoundaryRuns != 4 && *input.BoundaryRuns != 6) || *input.BoundaryRuns != input.RunsFromBat || (extra != "" && extra != "no_ball")) {
		return errors.New("boundary must match recorded runs off the bat")
	}
	if !input.IsWicket {
		if input.WicketType != nil || input.OutPlayerID != nil || input.FielderID != nil {
			return errors.New("dismissal details require a wicket")
		}
		return nil
	}
	if input.WicketType == nil || input.OutPlayerID == nil {
		return errors.New("dismissal type and dismissed batter are required")
	}
	kind := *input.WicketType
	if *input.OutPlayerID != input.StrikerID && (input.NonStrikerID == nil || *input.OutPlayerID != *input.NonStrikerID) {
		return ErrInvalidAssignment
	}
	switch kind {
	case "bowled", "caught", "caught_and_bowled", "lbw", "stumped", "hit_wicket":
		if *input.OutPlayerID != input.StrikerID || input.RunsFromBat != 0 || (extra != "" && extra != "wide") {
			return errors.New("this dismissal applies only to the striker and cannot score batting runs")
		}
	case "run_out", "obstructing_the_field":
	default:
		return errors.New("invalid wicket type")
	}
	if input.FielderID != nil && kind != "caught" && kind != "caught_and_bowled" && kind != "run_out" && kind != "stumped" {
		return errors.New("fielder is not supported for this dismissal")
	}
	if kind == "caught_and_bowled" && input.FielderID != nil && *input.FielderID != input.BowlerID {
		return errors.New("caught and bowled is credited to the bowler")
	}
	return nil
}

func runsAcrossEnds(ball models.RecordBallRequest) int {
	if ball.ExtraType == nil {
		return ball.RunsFromBat
	}
	switch *ball.ExtraType {
	case "wide":
		return ball.Extras - 1
	case "no_ball":
		return ball.RunsFromBat + ball.Extras - 1
	case "bye", "leg_bye":
		return ball.Extras
	}
	return ball.RunsFromBat
}

func permitsDismissal(kind string, extra *string, freeHit bool) bool {
	if kind == "run_out" || kind == "obstructing_the_field" {
		return true
	}
	if freeHit || (extra != nil && *extra == "no_ball") {
		return false
	}
	return extra == nil || *extra != "wide" || kind == "stumped" || kind == "hit_wicket"
}

type squadEligibility struct {
	batters map[string]bool
	bowlers map[string]bool
}

func getSquadEligibility(ctx context.Context, tx *sqlx.Tx, matchID, batting, bowling string) (squadEligibility, error) {
	var rows []struct {
		ID       string `db:"player_id"`
		Side     string `db:"team_id"`
		Eligible bool   `db:"eligible"`
	}
	err := tx.SelectContext(ctx, &rows, `SELECT mp.player_id,mp.team_id,
  NOT COALESCE(mp.is_retired,false) AND NOT COALESCE(s.is_out,false) AS eligible
  FROM match_players mp JOIN player_match_stats s
   ON (s.match_id,s.team_id,s.player_id)=(mp.match_id,mp.team_id,mp.player_id)
  WHERE mp.match_id=$1 AND (mp.team_id=$2 OR mp.team_id=$3)`, matchID, batting, bowling)
	result := squadEligibility{batters: map[string]bool{}, bowlers: map[string]bool{}}
	for _, row := range rows {
		if row.Side == batting && row.Eligible {
			result.batters[row.ID] = true
		}
		if row.Side == bowling {
			result.bowlers[row.ID] = true
		}
	}
	return result, err
}

func (s squadEligibility) validate(striker, partner, bowler *string, solo bool) error {
	if len(s.batters) == 0 || (len(s.batters) == 1 && !solo) {
		return ErrInningsAllOut
	}
	if striker != nil && !s.batters[*striker] {
		return ErrInvalidAssignment
	}
	if partner != nil && (!s.batters[*partner] || len(s.batters) == 1 || samePlayer(striker, partner)) {
		return ErrInvalidAssignment
	}
	if bowler != nil && (!s.bowlers[*bowler] || samePlayer(striker, bowler) || samePlayer(partner, bowler)) {
		return ErrInvalidAssignment
	}
	return nil
}

func samePlayer(first, second *string) bool {
	return first != nil && second != nil && *first == *second
}

func matchesAssigned(assigned, selected *string) bool {
	return assigned == nil || samePlayer(assigned, selected)
}
