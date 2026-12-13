package dbHelper

import (
	"context"
	"strings"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/jmoiron/sqlx"
)

func IsPlayerStatsExist(userID string) (bool, error) {

	var exist bool
	query := `SELECT EXISTS (SELECT 1 FROM player_stats WHERE user_id = $1)`
	err := database.DB.Get(&exist, query, userID)
	return exist, err
}

func CreatePlayerStats(tx *sqlx.Tx, userID string) error {
	query := `INSERT INTO player_stats (user_id, batting_style, bowling_style) VALUES ($1, 'Right Handed', 'Right Arm Fast')`
	_, err := tx.Exec(query, userID)
	return err
}

func AddGuest(ctx context.Context, name, phoneNo string) (playerID string, err error) {
	err = database.WithTransaction(ctx, func(tx *sqlx.Tx) error {
		playerID, err = addGuest(ctx, tx, name, phoneNo)
		return err
	})
	return playerID, err
}

func addGuest(ctx context.Context, tx *sqlx.Tx, name, phoneNo string) (string, error) {
	var userID, playerID string
	err := tx.GetContext(ctx, &userID, `INSERT INTO users(name,phone_no,password) VALUES($1,$2,'guest_account')
 ON CONFLICT(phone_no) WHERE archived_at IS NULL DO UPDATE SET updated_at=CURRENT_TIMESTAMP
 WHERE users.password='guest_account' RETURNING id`, name, phoneNo)
	if err != nil {
		return "", err
	}
	err = tx.GetContext(ctx, &playerID, `INSERT INTO player_stats(user_id,batting_style,bowling_style) VALUES($1,'Right Handed','Right Arm Fast')
 ON CONFLICT(user_id) DO UPDATE SET updated_at=CURRENT_TIMESTAMP WHERE player_stats.archived_at IS NULL RETURNING id`, userID)
	return playerID, err
}

func GetPlayerIDByUserID(userID string) (string, error) {
	var playerID string
	query := `SELECT id FROM player_stats WHERE user_id = $1`
	err := database.DB.Get(&playerID, query, userID)
	return playerID, err
}

func GetPlayerStatsByPlayerID(playerID string) (*models.PlayerStats, error) {
	var playerStats models.PlayerStats

	query := `
	SELECT 
		ps.id, ps.user_id,
		u.name, 
		COALESCE(ps.batting_style,'') AS batting_style, COALESCE(ps.bowling_style,'') AS bowling_style, ps.career_matches, ps.career_matches_won,
		ps.career_matches_lost, ps.career_runs, ps.career_balls_faced,
		ps.career_innings_batted, ps.career_not_outs, ps.career_highest_score,
		ps.career_ducks, ps.career_golden_ducks, ps.career_thirties, ps.career_fifties,
		ps.career_hundreds, ps.career_fours, ps.career_sixes,
		ps.strike_rate, ps.career_wickets, ps.career_balls_bowled,
		ps.career_runs_conceded, ps.career_maiden_overs, ps.career_wides,
		ps.career_no_balls, ps.career_best_bowling_wickets, ps.career_best_bowling_runs,
		ps.career_innings_bowled, ps.economy, ps.career_catches,
		ps.career_runouts, ps.career_stumpings, ps.career_total_points,
		ps.career_mvps, ps.created_at, ps.updated_at, ps.archived_at
	FROM player_stats ps
	JOIN users u ON ps.user_id = u.id
	WHERE (ps.id = $1 OR ps.user_id = $1) AND ps.archived_at IS NULL AND u.archived_at IS NULL
`
	err := database.DB.Get(&playerStats, query, playerID)

	if err != nil {
		return nil, err
	}
	return &playerStats, nil
}

func GetAllPlayersStats() ([]models.PlayerStats, error) {
	var playerStats []models.PlayerStats
	query := `
		SELECT 
			ps.id, ps.user_id, COALESCE(ps.batting_style,'') AS batting_style, COALESCE(ps.bowling_style,'') AS bowling_style,
			ps.career_matches, ps.career_matches_won, ps.career_matches_lost,
			ps.career_runs, ps.career_balls_faced, ps.career_innings_batted,
			ps.career_not_outs, ps.career_highest_score, ps.career_ducks,
			ps.career_golden_ducks, ps.career_thirties, ps.career_fifties, ps.career_hundreds,
			ps.career_fours, ps.career_sixes, ps.strike_rate,
			ps.career_wickets, ps.career_balls_bowled, ps.career_runs_conceded,
			ps.career_maiden_overs, ps.career_wides, ps.career_no_balls,
			ps.career_best_bowling_wickets, ps.career_best_bowling_runs,
			ps.career_innings_bowled, ps.economy, ps.career_catches,
			ps.career_runouts, ps.career_stumpings, ps.career_total_points,
			ps.career_mvps, ps.created_at, ps.updated_at, ps.archived_at, 
            u.name
		FROM player_stats AS ps
		JOIN users u ON ps.user_id = u.id 
		WHERE ps.archived_at IS NULL AND u.archived_at IS NULL
		ORDER BY ps.career_runs DESC
	`

	err := database.DB.Select(&playerStats, query)

	if err != nil {
		return nil, err
	}
	return playerStats, nil
}

// searchLikeEscaper neutralises LIKE wildcards typed by the user, so a search
// for "%" matches a literal percent sign instead of every player in the table.
var searchLikeEscaper = strings.NewReplacer(
	`\`, `\\`,
	`%`, `\%`,
	`_`, `\_`,
)

// SearchPlayerStats powers the public player picker.
//
// Anonymous callers can search names. Signed-in squad builders can also use an
// exact phone number and get the account ID needed for umpire nomination.
func SearchPlayerStats(ctx context.Context, query string, authenticated bool, limit, offset int) ([]models.PlayerSearchResponse, error) {
	playerStats := []models.PlayerSearchResponse{}

	search := "%" + searchLikeEscaper.Replace(query) + "%"

	sqlQuery := `
		SELECT
			ps.id AS player_id,
			CASE WHEN $2 AND COALESCE(u.password,'') NOT IN ('','guest_account') THEN ps.user_id END AS user_id,
			u.name,
			CASE
				WHEN $2 AND length(u.phone_no) > 4
					THEN repeat('*', length(u.phone_no) - 4) || right(u.phone_no, 4)
				ELSE ''
			END AS phone_no,
			ps.career_runs,
			ps.career_wickets
		FROM player_stats AS ps
		JOIN users u ON ps.user_id = u.id
		WHERE u.archived_at IS NULL AND ps.archived_at IS NULL
		  AND (u.name ILIKE $1 ESCAPE '\' OR ($2 AND $3 ~ '^[0-9]{10}$' AND u.phone_no = $3))
		ORDER BY ps.career_runs DESC, ps.id
		LIMIT $4 OFFSET $5`

	err := database.DB.SelectContext(ctx, &playerStats, sqlQuery, search, authenticated, query, limit, offset)
	if err != nil {
		return nil, err
	}
	return playerStats, nil
}

func UpdatePlayerStats(userID, playerID, battingStyle, bowlingStyle string) (bool, error) {
	query := `UPDATE player_stats SET batting_style = $1, bowling_style = $2, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $3 AND (id = $4 OR user_id = $4) AND archived_at IS NULL`
	result, err := database.DB.Exec(query, battingStyle, bowlingStyle, userID, playerID)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}
