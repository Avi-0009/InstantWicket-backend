package models

import "time"

type RecordedDelivery struct {
	NoBallExtraType *string    `db:"no_ball_extra_type" json:"no_ball_extra_type,omitempty"`
	ScoreAfter      *int       `json:"score_after" db:"score_after"`
	WicketsAfter    *int       `json:"wickets_after" db:"wickets_after"`
	LegalBallsAfter *int       `json:"legal_balls_after" db:"legal_balls_after"`
	ID              string     `json:"id" db:"id"`
	Sequence        int64      `json:"sequence" db:"delivery_seq"`
	Over            int        `json:"over" db:"over_number"`
	Ball            int        `json:"ball" db:"ball_number"`
	Legal           *bool      `json:"legal" db:"is_legal_ball"`
	BatterID        string     `json:"batter_id" db:"striker_id"`
	Batter          string     `json:"batter" db:"batter"`
	PartnerID       *string    `json:"partner_id" db:"non_striker_id"`
	Partner         string     `json:"partner" db:"partner"`
	BowlerID        string     `json:"bowler_id" db:"bowler_id"`
	Bowler          string     `json:"bowler" db:"bowler"`
	BatRuns         *int       `json:"bat_runs" db:"runs_from_bat"`
	Extras          *int       `json:"extras" db:"extras"`
	ExtraType       *string    `json:"extra_type" db:"extra_type"`
	Runs            *int       `json:"runs" db:"total_runs"`
	Boundary        *int       `json:"boundary" db:"boundary_runs"`
	Wicket          *bool      `json:"wicket" db:"is_wicket"`
	Dismissal       *string    `json:"dismissal" db:"wicket_type"`
	OutPlayerID     *string    `json:"out_player_id" db:"out_player_id"`
	OutPlayer       string     `json:"out_player" db:"out_player"`
	FielderID       *string    `json:"fielder_id" db:"fielder_id"`
	Fielder         string     `json:"fielder" db:"fielder"`
	FreeHit         *bool      `json:"free_hit" db:"recorded_free_hit"`
	RecordedAt      *time.Time `json:"recorded_at" db:"created_at"`
}

type CricketPoint struct {
	ID           string   `json:"id"`
	Position     int      `json:"position"`
	LegalBalls   int      `json:"legal_balls"`
	Runs         int      `json:"runs"`
	Wickets      int      `json:"wickets"`
	Wicket       bool     `json:"wicket"`
	CurrentRate  *float64 `json:"current_rate"`
	RequiredRate *float64 `json:"required_rate"`
}

type RecordedOver struct {
	Outcomes   DeliveryOutcomes `json:"outcomes"`
	Number     int              `json:"number"`
	Runs       int              `json:"runs"`
	Wickets    int              `json:"wickets"`
	LegalBalls int              `json:"legal_balls"`
}

type DeliveryOutcomes struct {
	Dot           int `json:"dot"`
	Wicket        int `json:"wicket"`
	Boundary      int `json:"boundary"`
	InPlay        int `json:"in_play"`
	Illegal       int `json:"illegal"`
	Unclassified  int `json:"unclassified"`
	LegalDots     int `json:"legal_dots"`
	BatBoundaries int `json:"bat_boundaries"`
}

type FallOfWicket struct {
	ID        string  `json:"id"`
	Player    string  `json:"player"`
	Dismissal *string `json:"dismissal"`
	Over      int     `json:"over"`
	Ball      int     `json:"ball"`
	Score     *int    `json:"score"`
	Number    *int    `json:"number"`
}

type Partnership struct {
	A          string `json:"a"`
	B          string `json:"b"`
	ARuns      int    `json:"a_runs"`
	BRuns      int    `json:"b_runs"`
	Extras     int    `json:"extras"`
	Runs       int    `json:"runs"`
	LegalBalls int    `json:"legal_balls"`
	End        string `json:"end"`
}

type InningsAnalytics struct {
	ID               string         `json:"id" db:"id"`
	TeamID           string         `json:"team_id" db:"batting_team_id"`
	Team             string         `json:"team" db:"team"`
	Number           int            `json:"number" db:"innings_no"`
	Status           string         `json:"status" db:"status"`
	CompletionReason *string        `json:"completion_reason" db:"completion_reason"`
	Score            *int           `json:"score" db:"total_runs"`
	Wickets          *int           `json:"wickets" db:"total_wickets"`
	LegalBalls       *int           `json:"legal_balls" db:"legal_balls"`
	Target           *int           `json:"target" db:"target_runs"`
	Tracked          bool           `json:"-" db:"delivery_tracking"`
	Coverage         string         `json:"coverage"`
	Capped           bool           `json:"capped"`
	Points           []CricketPoint `json:"points"`
	Overs            []RecordedOver `json:"overs"`
	Breakdown        map[string]int `json:"breakdown"`
	Partnerships     []Partnership  `json:"partnerships"`
	Falls            []FallOfWicket `json:"falls"`
}

type DeliveryPage struct {
	Deliveries []RecordedDelivery `json:"deliveries"`
	NextBefore *int64             `json:"next_before"`
}
