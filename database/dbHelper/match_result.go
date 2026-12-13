package dbHelper

import (
	"context"
	"errors"

	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/jmoiron/sqlx"
)

var ErrUnfinishedMatch = errors.New("finish both innings before recording a result")
var ErrInvalidAward = errors.New("player of the match must be in a match squad")

// storeMatchResult runs while holding the same match row lock used by scoring.
func storeMatchResult(ctx context.Context, tx *sqlx.Tx, matchID string, input models.FinishMatchRequest) (bool, error) {
	var match struct {
		Status string `db:"status"`
		Solo   bool   `db:"solo"`
	}
	if err := tx.GetContext(ctx, &match, "SELECT status,COALESCE(allow_solo_batting,false) AS solo FROM matches WHERE id=$1 FOR UPDATE", matchID); err != nil {
		return false, err
	}
	if match.Status == "completed" || (match.Status == "abandoned" && input.Abandon) {
		return false, nil
	}
	if match.Status != "ongoing" {
		return false, ErrMatchNotOngoing
	}
	if input.Abandon {
		if input.PlayerOfMatchID != nil {
			return false, ErrInvalidAward
		}
		_, err := tx.ExecContext(ctx, `UPDATE matches SET status='abandoned',result_type='no_result',winner_team_id=NULL,
   man_of_match=NULL,result_margin=NULL,updated_at=clock_timestamp() WHERE id=$1`, matchID)
		if err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE innings SET status='completed',completion_reason='abandoned',
   completed_at=clock_timestamp(),updated_at=clock_timestamp() WHERE match_id=$1 AND status='ongoing'`, matchID)
		return false, err
	}
	var innings []struct {
		No      int     `db:"innings_no"`
		Team    string  `db:"batting_team_id"`
		Runs    int     `db:"total_runs"`
		Wickets int     `db:"total_wickets"`
		Status  string  `db:"status"`
		Reason  *string `db:"completion_reason"`
	}
	if err := tx.SelectContext(ctx, &innings, `SELECT innings_no,batting_team_id,total_runs,total_wickets,status,completion_reason
 FROM innings WHERE match_id=$1 ORDER BY innings_no LIMIT 3`, matchID); err != nil {
		return false, err
	}
	if len(innings) != 2 || innings[0].No != 1 || innings[1].No != 2 || innings[0].Status != "completed" || innings[1].Status != "completed" {
		return false, ErrUnfinishedMatch
	}
	first, chase := innings[0], innings[1]
	if chase.Reason != nil && *chase.Reason == "manual" && chase.Runs <= first.Runs {
		return false, ErrUnfinishedMatch
	}
	if input.PlayerOfMatchID != nil {
		var valid bool
		if err := tx.GetContext(ctx, &valid, "SELECT EXISTS(SELECT 1 FROM match_players WHERE match_id=$1 AND player_id=$2)", matchID, *input.PlayerOfMatchID); err != nil {
			return false, err
		}
		if !valid {
			return false, ErrInvalidAward
		}
	}
	result := "tie"
	var winner *string
	var margin *int
	if chase.Runs > first.Runs {
		result, winner = "wickets", &chase.Team
		var remaining int
		if err := tx.GetContext(ctx, &remaining, "SELECT count(*) FROM match_players WHERE match_id=$1 AND team_id=$2 AND NOT COALESCE(is_retired,false)", matchID, chase.Team); err != nil {
			return false, err
		}
		remaining -= chase.Wickets
		if !match.Solo {
			remaining--
		}
		remaining = max(1, remaining)
		margin = &remaining
	} else if first.Runs > chase.Runs {
		result, winner = "runs", &first.Team
		diff := first.Runs - chase.Runs
		margin = &diff
	}
	_, err := tx.ExecContext(ctx, `UPDATE matches SET status='completed',winner_team_id=$2,result_type=$3,result_margin=$4,
  man_of_match=$5,updated_at=clock_timestamp() WHERE id=$1`, matchID, winner, result, margin, input.PlayerOfMatchID)
	return err == nil, err
}
