package models

type CreateMatch struct {
	TeamAID           string `json:"team_a_id"`
	TeamBID           string `json:"team_b_id"`
	TossWinnerTeamID  string `json:"toss_winner_team_id"`
	TossDecision      string `json:"toss_decision"`
	AllowCommonPlayer bool   `json:"allow_common_player"`
	AllowSoloBatting  bool   `json:"allow_solo_batting"`
	OversLimit        int64  `json:"overs_limit"`
	UmpireID          string `json:"umpire_id"`
}

// StartLiveMatchRequest is the match-creation payload. The binding tags make
// Gin reject malformed setups before any team or player rows are written; the
// handler used to accept a blank team name or a zero-over match.
type StartLiveMatchRequest struct {
	RequestID         string             `json:"request_id" binding:"omitempty,uuid"`
	TeamAName         string             `json:"team_a_name" binding:"required,max=60"`
	TeamBName         string             `json:"team_b_name" binding:"required,max=60"`
	TeamAPlayers      []MatchPlayerInput `json:"team_a_players" binding:"required,min=1,max=20,dive"`
	TeamBPlayers      []MatchPlayerInput `json:"team_b_players" binding:"required,min=1,max=20,dive"`
	TossWinner        string             `json:"toss_winner_team_id" binding:"required,oneof=A B"`
	TossDecision      string             `json:"toss_decision" binding:"required,oneof=bat bowl"`
	AllowCommonPlayer bool               `json:"allow_common_player"`
	AllowSoloBatting  bool               `json:"allow_solo_batting"`
	OversLimit        int64              `json:"overs_limit" binding:"required,min=1,max=50"`
	UmpireID          string             `json:"umpire_id"`
}

type FinishMatchRequest struct {
	Abandon         bool    `json:"abandon"`
	PlayerOfMatchID *string `json:"player_of_match_id" binding:"omitempty,uuid"`
}

type Match struct {
	ResultType        *string       `db:"result_type" json:"result_type"`
	ResultMargin      *int          `db:"result_margin" json:"result_margin"`
	ID                string        `db:"id" json:"id"`
	TeamAID           string        `db:"team_a_id" json:"team_a_id"`
	TeamAName         string        `db:"team_a_name" json:"team_a_name"`
	TeamAPlayers      []MatchPlayer `json:"team_a_players"`
	TeamBID           string        `db:"team_b_id" json:"team_b_id"`
	TeamBName         string        `db:"team_b_name" json:"team_b_name"`
	TeamBPlayers      []MatchPlayer `json:"team_b_players"`
	TossWinner        *string       `db:"toss_winner_team_id" json:"toss_winner_team_id"`
	TossDecision      *string       `db:"toss_decision" json:"toss_decision"`
	AllowCommonPlayer *bool         `db:"allow_common_player" json:"allow_common_player"`
	AllowSoloBatting  *bool         `db:"allow_solo_batting" json:"allow_solo_batting"`
	OversLimit        int64         `db:"overs_limit" json:"overs_limit"`
	Status            *string       `db:"status" json:"status"`
	WinnerTeamID      *string       `db:"winner_team_id" json:"winner_team_id"`
	ManOfMatch        *string       `db:"man_of_match" json:"man_of_match"`
	WorstPlayer       *string       `db:"worst_player" json:"worst_player"`
	UmpireID          *string       `db:"umpire_id" json:"umpire_id"`
	CreatedBy         string        `db:"created_by" json:"created_by"`
	UmpireName        *string       `db:"umpire_name" json:"umpire_name"`
	CreatorName       *string       `db:"creator_name" json:"creator_name"`
	CreatedAt         *string       `db:"created_at" json:"created_at"`
	UpdatedAt         *string       `db:"updated_at" json:"updated_at"`
	LiveScore         *int          `db:"live_score" json:"score"`
	LiveWickets       *int          `db:"live_wickets" json:"wickets"`
	LiveLegalBalls    *int          `db:"live_legal_balls" json:"legal_balls"`
	TargetRuns        *int          `db:"target_runs" json:"target"`
	StrikerName       *string       `db:"striker_name" json:"striker_name"`
	NonStrikerName    *string       `db:"non_striker_name" json:"non_striker_name"`
	BowlerName        *string       `db:"bowler_name" json:"bowler_name"`
	TeamAScore        *int          `db:"team_a_score" json:"team_a_score"`
	TeamAWickets      *int          `db:"team_a_wickets" json:"team_a_wickets"`
	TeamABalls        *int          `db:"team_a_balls" json:"team_a_balls"`
	TeamBScore        *int          `db:"team_b_score" json:"team_b_score"`
	TeamBWickets      *int          `db:"team_b_wickets" json:"team_b_wickets"`
	TeamBBalls        *int          `db:"team_b_balls" json:"team_b_balls"`
}

// for incoming match creation

type MatchPlayerInput struct {
	ID             string `db:"id" json:"id"` // This is the player_stats ID
	Name           string `db:"name" json:"name" binding:"required,max=60"`
	PhoneNo        string `db:"phone_no" json:"phone_no"`
	IsCommonPlayer bool   `db:"is_common_player" json:"is_common_player"`
	IsCaptain      bool   `db:"is_captain" json:"is_captain"`
	IsWicketKeeper bool   `db:"is_wicket_keeper" json:"is_wicket_keeper"`
}

// for outgoing player fetching

type MatchPlayer struct {
	TeamID         string `db:"team_id" json:"team_id"`
	ID             string `db:"id" json:"id"`
	Name           string `db:"name" json:"name"`
	IsCommonPlayer *bool  `db:"is_common_player" json:"is_common_player"`
	IsCaptain      *bool  `db:"is_captain" json:"is_captain"`
	IsWicketKeeper *bool  `db:"is_wicket_keeper" json:"is_wicket_keeper"`
	IsRetired      *bool  `db:"is_retired" json:"is_retired"`
	ReturnedToPlay *bool  `db:"returned_to_play" json:"returned_to_play"`
}
