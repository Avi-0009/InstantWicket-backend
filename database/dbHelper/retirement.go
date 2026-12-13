package dbHelper

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/jmoiron/sqlx"
)

var ErrRetirementUndo = errors.New("a retirement or return followed the last delivery; resolve player availability before continuing")

func SetRetirement(ctx context.Context, inningsID, playerID string, returning bool, expectedSequence int64) error {
	return database.WithTransaction(ctx, func(tx *sqlx.Tx) error {
		var lockedMatch string
		lockErr := tx.GetContext(ctx, &lockedMatch, `SELECT m.id FROM matches m JOIN innings i ON i.match_id=m.id
    WHERE i.id=$1 FOR UPDATE OF m`, inningsID)
		if errors.Is(lockErr, sql.ErrNoRows) {
			return ErrInningsNotOngoing
		}
		if lockErr != nil {
			return lockErr
		}

		var state struct {
			MatchID       string  `db:"match_id"`
			MatchStatus   string  `db:"match_status"`
			InningsStatus string  `db:"innings_status"`
			Reason        *string `db:"completion_reason"`
			Batting       string  `db:"batting_team_id"`
			Bowling       string  `db:"bowling_team_id"`
			Solo          bool    `db:"solo"`
			Striker       *string `db:"striker_id"`
			Partner       *string `db:"non_striker_id"`
			Sequence      int64   `db:"seq"`
		}
		err := tx.GetContext(ctx, &state, `SELECT m.id AS match_id,m.status AS match_status,i.status AS innings_status,
     i.completion_reason,i.batting_team_id,i.bowling_team_id,COALESCE(m.allow_solo_batting,false) AS solo,
     l.striker_id,l.non_striker_id,COALESCE((SELECT max(delivery_seq) FROM balls WHERE innings_id=i.id),0) AS seq
    FROM matches m JOIN innings i ON i.match_id=m.id JOIN live_match_stats l ON l.innings_id=i.id WHERE i.id=$1`, inningsID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInningsNotOngoing
		}
		if err != nil {
			return err
		}
		if state.MatchStatus != "ongoing" {
			return ErrMatchNotOngoing
		}
		reopen := returning && state.Reason != nil && *state.Reason == "retired_hurt"
		if state.InningsStatus != "ongoing" && !reopen {
			return ErrInningsNotOngoing
		}
		if state.Sequence != expectedSequence {
			return ErrStaleDelivery
		}
		if !returning && !samePlayer(state.Striker, &playerID) && !samePlayer(state.Partner, &playerID) {
			return ErrInvalidAssignment
		}
		res, err := tx.ExecContext(ctx, `UPDATE match_players mp SET is_retired=$4,returned_to_play=CASE WHEN $4 THEN false ELSE true END
   FROM player_match_stats s WHERE (mp.match_id,mp.team_id,mp.player_id)=(s.match_id,s.team_id,s.player_id)
    AND mp.match_id=$1 AND mp.team_id=$2 AND mp.player_id=$3 AND COALESCE(mp.is_retired,false)<>$4 AND NOT COALESCE(s.is_out,false)`,
			state.MatchID, state.Batting, playerID, !returning)
		if err != nil {
			return err
		}
		changed, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return ErrInvalidAssignment
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO scoring_retirement_events(innings_id,player_id,is_retired) VALUES($1,$2,$3)", inningsID, playerID, !returning); err != nil {
			return err
		}
		squad, err := getSquadEligibility(ctx, tx, state.MatchID, state.Batting, state.Bowling)
		if err != nil {
			return err
		}
		if returning {
			if reopen && (len(squad.batters) > 1 || (state.Solo && len(squad.batters) == 1)) {
				_, err = tx.ExecContext(ctx, "UPDATE innings SET status='ongoing',completion_reason=NULL,completed_at=NULL,updated_at=clock_timestamp() WHERE id=$1", inningsID)
			}
			return err
		}
		if samePlayer(state.Striker, &playerID) {
			state.Striker = nil
		}
		if samePlayer(state.Partner, &playerID) {
			state.Partner = nil
		}
		if state.Solo && len(squad.batters) == 1 && state.Striker == nil {
			state.Striker, state.Partner = state.Partner, nil
		}
		if _, err = tx.ExecContext(ctx, `UPDATE live_match_stats SET striker_id=$2,non_striker_id=$3,
    partnership_runs=0,partnership_balls=0,last_updated=clock_timestamp() WHERE innings_id=$1`, inningsID, state.Striker, state.Partner); err != nil {
			return err
		}
		if len(squad.batters) == 0 || (len(squad.batters) == 1 && !state.Solo) {
			_, err = tx.ExecContext(ctx, `UPDATE innings SET status='completed',completion_reason='retired_hurt',
     completed_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1`, inningsID)
		}
		return err
	})
}
