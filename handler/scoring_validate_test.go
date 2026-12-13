package handler

import (
	"testing"

	"github.com/Avi-0009/InstantWicket-backend/models"
)

func validBall() models.RecordBallRequest {
	return models.RecordBallRequest{
		InningsID:   "innings-1",
		OverNumber:  0,
		BallNumber:  1,
		StrikerID:   "striker",
		BowlerID:    "bowler",
		IsLegalBall: true,
		RunsFromBat: 1,
	}
}

func strptr(s string) *string { return &s }

func TestValidateBallAcceptsOrdinaryDelivery(t *testing.T) {
	if err := validateBall(validBall()); err != nil {
		t.Fatalf("validateBall(valid) = %v, want nil", err)
	}
}

func TestValidateBallRejectsBadInput(t *testing.T) {
	tests := map[string]func(*models.RecordBallRequest){
		"negative runs":        func(b *models.RecordBallRequest) { b.RunsFromBat = -1 },
		"negative extras":      func(b *models.RecordBallRequest) { b.Extras = -2 },
		"impossible bat runs":  func(b *models.RecordBallRequest) { b.RunsFromBat = 7 },
		"ball number zero":     func(b *models.RecordBallRequest) { b.BallNumber = 0 },
		"ball number seven":    func(b *models.RecordBallRequest) { b.BallNumber = 7 },
		"negative over":        func(b *models.RecordBallRequest) { b.OverNumber = -1 },
		"striker is bowler":    func(b *models.RecordBallRequest) { b.BowlerID = b.StrikerID },
		"striker is nonstrike": func(b *models.RecordBallRequest) { b.NonStrikerID = &b.StrikerID },
		"unknown extra type":   func(b *models.RecordBallRequest) { b.ExtraType = strptr("free_hit") },
		"wide without penalty": func(b *models.RecordBallRequest) {
			b.ExtraType = strptr("wide")
			b.Extras = 0
		},
		"wide marked legal":   func(b *models.RecordBallRequest) { b.ExtraType = strptr("wide"); b.Extras = 1 },
		"wicket without type": func(b *models.RecordBallRequest) { b.IsWicket = true },
		"unknown wicket type": func(b *models.RecordBallRequest) {
			b.IsWicket = true
			b.WicketType = strptr("vibes")
		},
		"wicket type without wicket": func(b *models.RecordBallRequest) {
			b.WicketType = strptr("bowled")
		},
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			ball := validBall()
			mutate(&ball)
			if err := validateBall(ball); err == nil {
				t.Fatalf("validateBall(%s) = nil, want error", name)
			}
		})
	}
}

// Every wicket type the scoring UI can produce must survive validation.
func TestValidateBallAcceptsAllUIWicketTypes(t *testing.T) {
	for _, wicket := range []string{
		"bowled", "caught", "run_out", "lbw", "stumped", "hit_wicket", "caught_and_bowled", "obstructing_the_field",
	} {
		t.Run(wicket, func(t *testing.T) {
			ball := validBall()
			ball.IsWicket = true
			ball.WicketType = strptr(wicket)
			ball.OutPlayerID = &ball.StrikerID
			ball.RunsFromBat = 0
			if err := validateBall(ball); err != nil {
				t.Fatalf("validateBall(%s) = %v, want nil", wicket, err)
			}
		})
	}
}

func TestValidateBallAcceptsExtras(t *testing.T) {
	for _, extra := range []string{"wide", "no_ball", "bye", "leg_bye"} {
		t.Run(extra, func(t *testing.T) {
			ball := validBall()
			ball.ExtraType = strptr(extra)
			ball.IsLegalBall = extra != "wide" && extra != "no_ball"
			ball.Extras = 1
			ball.RunsFromBat = 0
			if err := validateBall(ball); err != nil {
				t.Fatalf("validateBall(%s) = %v, want nil", extra, err)
			}
		})
	}
}
