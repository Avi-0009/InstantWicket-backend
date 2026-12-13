package models

import "encoding/json"

type CreatePlayerStats struct {
	BattingStyle string `json:"batting_style"`
	BowlingStyle string `json:"bowling_style"`
}

type AddGuestPlayer struct {
	Name    string `json:"name" binding:"required,max=60"`
	PhoneNo string `json:"phone_no" binding:"required,len=10,numeric"`
}

type UpdatePlayerStats struct {
	BattingStyle string `json:"batting_style"`
	BowlingStyle string `json:"bowling_style"`
}

type PlayerSearchResponse struct {
	PlayerID string  `db:"player_id" json:"player_id"`
	UserID   *string `db:"user_id" json:"user_id,omitempty"`
	Name     string  `db:"name" json:"name"`
	// PhoneNo is masked to the last four digits; see SearchPlayerStats.
	PhoneNo       string `db:"phone_no" json:"phone_no,omitempty"`
	CareerRuns    int64  `db:"career_runs" json:"career_runs"`
	CareerWickets int64  `db:"career_wickets" json:"career_wickets"`
}
type PlayerStats struct {
	ID                       string  `db:"id" json:"id"`
	UserID                   string  `db:"user_id" json:"-"`
	Name                     string  `db:"name" json:"name"`
	BattingStyle             string  `db:"batting_style" json:"batting_style"`
	BowlingStyle             string  `db:"bowling_style" json:"bowling_style"`
	CareerMatches            int64   `db:"career_matches" json:"career_matches"`
	CareerMatchesWon         int64   `db:"career_matches_won" json:"career_matches_won"`
	CareerMatchesLost        int64   `db:"career_matches_lost" json:"career_matches_lost"`
	CareerRuns               int64   `db:"career_runs" json:"career_runs"`
	CareerBallsFaced         int64   `db:"career_balls_faced" json:"career_balls_faced"`
	CareerInningsBatted      int64   `db:"career_innings_batted" json:"career_innings_batted"`
	CareerNotOuts            int64   `db:"career_not_outs" json:"career_not_outs"`
	CareerHighestScore       int     `db:"career_highest_score" json:"career_highest_score"`
	CareerDucks              int64   `db:"career_ducks" json:"career_ducks"`
	CareerGoldenDucks        int64   `db:"career_golden_ducks" json:"career_golden_ducks"`
	CareerThirties           int64   `db:"career_thirties" json:"career_thirties"`
	CareerFifties            int64   `db:"career_fifties" json:"career_fifties"`
	CareerHundreds           int64   `db:"career_hundreds" json:"career_hundreds"`
	CareerFours              int64   `db:"career_fours" json:"career_fours"`
	CareerSixes              int64   `db:"career_sixes" json:"career_sixes"`
	StrikeRate               float64 `db:"strike_rate" json:"strike_rate"`
	CareerWickets            int64   `db:"career_wickets" json:"career_wickets"`
	CareerBallsBowled        int64   `db:"career_balls_bowled" json:"career_balls_bowled"`
	CareerRunsConceded       int64   `db:"career_runs_conceded" json:"career_runs_conceded"`
	CareerMaidenOvers        int64   `db:"career_maiden_overs" json:"career_maiden_overs"`
	CareerWides              int64   `db:"career_wides" json:"career_wides"`
	CareerNoBalls            int64   `db:"career_no_balls" json:"career_no_balls"`
	CareerBestBowlingWickets int     `db:"career_best_bowling_wickets" json:"career_best_bowling_wickets"`
	CareerBestBowlingRuns    int     `db:"career_best_bowling_runs" json:"career_best_bowling_runs"`
	CareerInningsBowled      int64   `db:"career_innings_bowled" json:"career_innings_bowled"`
	Economy                  float64 `db:"economy" json:"economy"`
	CareerCatches            int64   `db:"career_catches" json:"career_catches"`
	CareerRunouts            int64   `db:"career_runouts" json:"career_runouts"`
	CareerStumpings          int64   `db:"career_stumpings" json:"career_stumpings"`
	CareerTotalPoints        int64   `db:"career_total_points" json:"career_total_points"`
	CareerMVPS               int64   `db:"career_mvps" json:"career_mvps"`
	CreatedAt                string  `db:"created_at" json:"created_at"`
	UpdatedAt                string  `db:"updated_at" json:"updated_at"`
	ArchivedAt               *string `db:"archived_at" json:"archived_at"`
}

// PlayerMatchSummary is one row of a player's match history: the match, plus
// what that player did in it.
type PlayerMatchSummary struct {
	RecordedBowlingDismissals json.RawMessage `json:"recorded_bowling_dismissals" db:"recorded_bowling_dismissals"`
	Dismissals                int             `db:"dismissals" json:"dismissals"`
	Fours                     *int            `db:"fours" json:"fours"`
	Sixes                     *int            `db:"sixes" json:"sixes"`
	MatchID                   string          `db:"match_id" json:"match_id"`
	Status                    string          `db:"status" json:"status"`
	CreatedAt                 *string         `db:"created_at" json:"created_at"`
	OversLimit                int64           `db:"overs_limit" json:"overs_limit"`
	TeamAName                 string          `db:"team_a_name" json:"team_a_name"`
	TeamBName                 string          `db:"team_b_name" json:"team_b_name"`
	TeamAID                   string          `db:"team_a_id" json:"team_a_id"`
	TeamBID                   string          `db:"team_b_id" json:"team_b_id"`
	WinnerTeamID              *string         `db:"winner_team_id" json:"winner_team_id"`
	TeamID                    string          `db:"team_id" json:"team_id"`
	RunsScored                int             `db:"runs_scored" json:"runs_scored"`
	BallsPlayed               int             `db:"balls_played" json:"balls_played"`
	IsOut                     bool            `db:"is_out" json:"is_out"`
	WicketsTaken              int             `db:"wickets_taken" json:"wickets_taken"`
	BallsBowled               int             `db:"balls_bowled" json:"balls_bowled"`
	RunsConceded              int             `db:"runs_conceded" json:"runs_conceded"`
	Catches                   int             `db:"catches" json:"catches"`
	Runouts                   int             `db:"runouts" json:"runouts"`
	Stumpings                 int             `db:"stumpings" json:"stumpings"`
	HasBatted                 bool            `db:"has_batted" json:"has_batted"`
	IsMVP                     bool            `db:"is_mvp" json:"is_mvp"`
}
