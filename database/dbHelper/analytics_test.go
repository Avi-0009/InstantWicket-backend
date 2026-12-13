package dbHelper

import (
	"github.com/Avi-0009/InstantWicket-backend/models"
	"testing"
)

func syntheticDelivery(id string, over, ball, bat, extras, boundary int, legal, wicket bool, extra string) models.RecordedDelivery {
	partner := "b"
	delivery := models.RecordedDelivery{ID: id, Over: over, Ball: ball, BatterID: "a", Batter: "Opener", PartnerID: &partner, Partner: "Partner",
		Legal: &legal, BatRuns: &bat, Extras: &extras, Boundary: &boundary, Runs: intPointer(bat + extras), Wicket: &wicket}
	if extra != "" {
		delivery.ExtraType = &extra
	}
	return delivery
}

func TestRecordedAnalyticsReconcilesExtrasAndOvers(t *testing.T) {
	innings := models.InningsAnalytics{Tracked: true, Score: intPointer(19), Wickets: intPointer(1), LegalBalls: intPointer(7), Target: intPointer(25), Number: 2, Status: "ongoing"}
	deliveries := []models.RecordedDelivery{
		syntheticDelivery("w1", 0, 1, 0, 1, 0, false, false, "wide"),
		syntheticDelivery("w2", 0, 1, 0, 1, 0, false, false, "wide"),
		syntheticDelivery("noball", 0, 1, 4, 1, 4, false, false, "no_ball"),
		syntheticDelivery("b1", 0, 1, 0, 1, 0, true, false, "bye"),
		syntheticDelivery("b2", 0, 2, 0, 1, 0, true, false, "leg_bye"),
		syntheticDelivery("b3", 0, 3, 4, 0, 0, true, false, ""),
		syntheticDelivery("b4", 0, 4, 6, 0, 6, true, false, ""),
		syntheticDelivery("b5", 0, 5, 0, 0, 0, true, true, ""),
		syntheticDelivery("b6", 0, 6, 0, 0, 0, true, false, ""),
		syntheticDelivery("b7", 1, 1, 0, 0, 0, true, false, ""),
	}
	summarizeInnings(&innings, deliveries, 2)
	if innings.Coverage != "complete" || len(innings.Points) != 10 || len(innings.Overs) != 2 {
		t.Fatalf("unexpected innings coverage or counts: %+v", innings)
	}
	if innings.Overs[0].Runs != 19 || innings.Overs[0].LegalBalls != 6 || innings.Overs[1].LegalBalls != 1 {
		t.Fatal("over miscounts illegal deliveries")
	}
	first, last := innings.Overs[0].Outcomes, innings.Overs[1].Outcomes
	if first.Illegal != 3 || first.Wicket != 1 || first.Boundary != 1 || first.InPlay != 3 || first.Dot != 1 ||
		first.LegalDots != 2 || first.BatBoundaries != 2 || last.Dot != 1 || last.LegalDots != 1 {
		t.Fatalf("delivery outcomes did not reconcile: %+v, final over: %+v", first, last)
	}
	if innings.Breakdown["boundary"] != 10 || innings.Breakdown["other_bat"] != 4 || innings.Breakdown["wide"] != 2 || innings.Breakdown["no_ball"] != 1 || innings.Breakdown["bye"] != 1 || innings.Breakdown["leg_bye"] != 1 {
		t.Fatalf("breakdown: %+v", innings.Breakdown)
	}
	if innings.Points[0].CurrentRate != nil || *innings.Points[0].RequiredRate != 12 || *innings.Points[9].CurrentRate != 19*6.0/7 ||
		*innings.Falls[0].Score != 19 || *innings.Falls[0].Number != 1 {
		t.Fatal("rates or falls incorrectly reconstructed")
	}
	if len(innings.Partnerships) != 2 || innings.Partnerships[0].Runs != 19 || innings.Partnerships[0].Extras != 5 || innings.Partnerships[0].End != "wicket" {
		t.Fatalf("partnership accounting: %+v", innings.Partnerships)
	}
}

func TestPartialAnalyticsKeepsUnknowns(t *testing.T) {
	first := syntheticDelivery("only", 3, 5, 6, 0, 0, true, true, "")
	first.Boundary = nil
	innings := models.InningsAnalytics{Tracked: false, Score: intPointer(49), Wickets: intPointer(3), LegalBalls: intPointer(24)}
	summarizeInnings(&innings, []models.RecordedDelivery{first}, 10)
	if innings.Coverage != "partial" || innings.Points[0].Position != 23 || innings.Points[0].CurrentRate != nil ||
		innings.Falls[0].Score != nil || innings.Falls[0].Number != nil || innings.Breakdown["unclassified_bat"] != 6 {
		t.Fatalf("partial history implied a complete innings: %+v", innings)
	}
	summarizeInnings(&innings, nil, 10)
	if innings.Coverage != "scorecard_only" || len(innings.Points) != 0 {
		t.Fatal("scorecard figures became fabricated deliveries")
	}
}

func TestOnlyCreditedDismissalsCountForBowler(t *testing.T) {
	for _, kind := range []string{"run_out", "retired_hurt", "obstructing_the_field"} {
		if creditsBowler(true, &kind) {
			t.Fatalf("%s credited to bowler", kind)
		}
	}
	for _, kind := range []string{"bowled", "caught", "caught_and_bowled", "lbw", "stumped", "hit_wicket"} {
		if !creditsBowler(true, &kind) {
			t.Fatalf("%s not credited to bowler", kind)
		}
	}
}
