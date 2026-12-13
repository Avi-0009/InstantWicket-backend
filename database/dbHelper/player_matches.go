package dbHelper

import (
	"context"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/models"
)

// GetPlayerMatches accepts a player_stats ID or its underlying user ID. A
// player on both sides has one row with the recorded figures from both sides.
// Team A is used for the legacy single team_id field in that case.
func GetPlayerMatches(ctx context.Context, playerID string, limit, offset int) ([]models.PlayerMatchSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	query := `
		WITH resolved AS (
			SELECT ps.id FROM player_stats ps JOIN users u ON u.id = ps.user_id
			WHERE (ps.id = $1 OR ps.user_id = $1) AND ps.archived_at IS NULL AND u.archived_at IS NULL
			ORDER BY (ps.id = $1) DESC, ps.id
			LIMIT 1
		), candidate_matches AS (
			SELECT DISTINCT pms.match_id
			FROM player_match_stats pms JOIN resolved r ON pms.player_id = r.id
		), page AS (
			SELECT m.* FROM matches m JOIN candidate_matches c ON c.match_id = m.id
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT $2 OFFSET $3
		), figures AS (
			SELECT pms.match_id, pms.player_id,
				(array_agg(pms.team_id ORDER BY (pms.team_id = m.team_a_id) DESC, pms.team_id))[1] AS team_id,
				SUM(pms.runs_scored) AS runs_scored, SUM(pms.balls_played) AS balls_played,
				BOOL_OR(pms.is_out) AS is_out, COUNT(*) FILTER (WHERE pms.is_out) AS dismissals,
    SUM(pms.fours) AS fours, SUM(pms.sixes) AS sixes,
				SUM(pms.wickets_taken) AS wickets_taken, SUM(pms.balls_bowled) AS balls_bowled,
				SUM(pms.runs_conceded) AS runs_conceded, SUM(pms.catches) AS catches,
				SUM(pms.runouts) AS runouts, SUM(pms.stumpings) AS stumpings
			FROM player_match_stats pms JOIN page m ON m.id = pms.match_id JOIN resolved r ON r.id = pms.player_id
			GROUP BY pms.match_id, pms.player_id
		), dismissal_counts AS (
			SELECT i.match_id, b.wicket_type, COUNT(*) AS total
			FROM page m JOIN innings i ON i.match_id = m.id
			JOIN balls b ON b.innings_id = i.id
			JOIN resolved r ON r.id = b.bowler_id
			WHERE b.credited_bowler_wicket AND b.is_wicket AND b.wicket_type IS NOT NULL
			GROUP BY i.match_id, b.wicket_type
		), dismissal_kinds AS (
			SELECT match_id, jsonb_object_agg(wicket_type, total) AS recorded_bowling_dismissals
			FROM dismissal_counts GROUP BY match_id
		)
		SELECT m.id AS match_id, m.status, m.created_at, m.overs_limit,
			ta.name AS team_a_name, tb.name AS team_b_name,
			m.team_a_id, m.team_b_id, m.winner_team_id,
			p.team_id, p.runs_scored, p.balls_played, p.is_out, p.wickets_taken,
			p.balls_bowled, p.runs_conceded, p.catches, p.runouts, p.stumpings, p.dismissals, p.fours, p.sixes,
			(p.balls_played > 0 OR p.runs_scored > 0 OR p.is_out) AS has_batted,
			COALESCE(m.man_of_match = p.player_id, false) AS is_mvp,
 COALESCE(d.recorded_bowling_dismissals, '{}'::jsonb) AS recorded_bowling_dismissals
		FROM figures p
		JOIN page m ON m.id = p.match_id
 LEFT JOIN dismissal_kinds d ON d.match_id = m.id
		JOIN teams ta ON ta.id = m.team_a_id
		JOIN teams tb ON tb.id = m.team_b_id
		ORDER BY m.created_at DESC, m.id DESC`

	rows := []models.PlayerMatchSummary{}
	err := database.DB.SelectContext(ctx, &rows, query, playerID, limit, offset)
	return rows, err
}
