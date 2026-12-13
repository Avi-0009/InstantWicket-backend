package dbHelper

import (
	"context"
	"database/sql"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/models"
)

const analyticsDeliveryLimit = 1500

const recordedDeliveryQuery = `SELECT b.id,b.delivery_seq,b.over_number,b.ball_number,b.is_legal_ball,
 b.striker_id,COALESCE(su.name,'') AS batter,b.non_striker_id,COALESCE(nu.name,'') AS partner,
 b.bowler_id,COALESCE(bu.name,'') AS bowler,b.runs_from_bat,b.extras,b.extra_type,b.no_ball_extra_type,b.total_runs,
 b.boundary_runs,b.is_wicket,b.wicket_type,b.out_player_id,COALESCE(ou.name,'') AS out_player,
 b.fielder_id,COALESCE(fu.name,'') AS fielder,b.recorded_free_hit,b.created_at,
 b.score_after,b.wickets_after,b.legal_balls_after
 FROM balls b
 LEFT JOIN player_stats sp ON sp.id=b.striker_id LEFT JOIN users su ON su.id=sp.user_id
 LEFT JOIN player_stats np ON np.id=b.non_striker_id LEFT JOIN users nu ON nu.id=np.user_id
 LEFT JOIN player_stats bp ON bp.id=b.bowler_id LEFT JOIN users bu ON bu.id=bp.user_id
 LEFT JOIN player_stats op ON op.id=b.out_player_id LEFT JOIN users ou ON ou.id=op.user_id
 LEFT JOIN player_stats fp ON fp.id=b.fielder_id LEFT JOIN users fu ON fu.id=fp.user_id `

func MatchAnalytics(ctx context.Context, matchID string) ([]models.InningsAnalytics, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := database.DB.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var limit int
	if err = tx.GetContext(ctx, &limit, `SELECT overs_limit FROM matches WHERE id=$1`, matchID); err != nil {
		return nil, err
	}
	innings := make([]models.InningsAnalytics, 0, 2)
	err = tx.SelectContext(ctx, &innings, `SELECT i.id,i.batting_team_id,t.name AS team,i.innings_no,
  COALESCE(i.status,'unknown') AS status,i.completion_reason,i.total_runs,i.total_wickets,i.legal_balls,
  i.target_runs,i.delivery_tracking FROM innings i JOIN teams t ON t.id=i.batting_team_id
  WHERE i.match_id=$1 ORDER BY i.innings_no,i.id LIMIT 4`, matchID)
	if err != nil {
		return nil, err
	}
	for n := range innings {
		var deliveries []models.RecordedDelivery
		err = tx.SelectContext(ctx, &deliveries, recordedDeliveryQuery+
			`WHERE b.innings_id=$1 ORDER BY b.delivery_seq LIMIT $2`, innings[n].ID, analyticsDeliveryLimit+1)
		if err != nil {
			return nil, err
		}
		if len(deliveries) > analyticsDeliveryLimit {
			innings[n].Capped = true
			deliveries = deliveries[:analyticsDeliveryLimit]
		}
		summarizeInnings(&innings[n], deliveries, limit)
	}
	return innings, tx.Commit()
}

func MatchDeliveryPage(ctx context.Context, matchID, inningsID string, before *int64, limit int) (models.DeliveryPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result := models.DeliveryPage{Deliveries: make([]models.RecordedDelivery, 0, limit+1)}
	query := recordedDeliveryQuery + `JOIN innings i ON i.id=b.innings_id
  WHERE i.match_id=$1 AND b.innings_id=$2 `
	args := []any{matchID, inningsID, limit + 1}
	if before != nil {
		query += `AND b.delivery_seq<$4 `
		args = append(args, *before)
	}
	err := database.DB.SelectContext(ctx, &result.Deliveries, query+`ORDER BY b.delivery_seq DESC LIMIT $3`, args...)
	if err == nil && len(result.Deliveries) > limit {
		result.Deliveries = result.Deliveries[:limit]
		cursor := result.Deliveries[limit-1].Sequence
		result.NextBefore = &cursor
	}
	return result, err
}

func GetDeliveryReceipt(ctx context.Context, inningsID, requestID string) (models.DeliveryReceipt, error) {
	var receipt models.DeliveryReceipt
	err := database.DB.GetContext(ctx, &receipt, `SELECT delivery_id,delivery_seq,undone_at IS NOT NULL AS undone
    FROM scoring_delivery_requests WHERE innings_id=$1 AND request_id=$2`, inningsID, requestID)
	return receipt, err
}

func cricketRate(numerator, balls int) *float64 {
	if balls <= 0 {
		return nil
	}
	value := float64(numerator) * 6 / float64(balls)
	return &value
}

func summarizeInnings(i *models.InningsAnalytics, deliveries []models.RecordedDelivery, oversLimit int) {
	i.Points = make([]models.CricketPoint, 0, len(deliveries))
	i.Overs = []models.RecordedOver{}
	i.Partnerships = []models.Partnership{}
	i.Falls = []models.FallOfWicket{}
	i.Breakdown = map[string]int{}
	complete := i.Tracked && !i.Capped
	runs, wickets, legal := 0, 0, 0
	var current models.Partnership
	var firstID, secondID string
	closePair := func(reason string) {
		if firstID != "" {
			current.End = reason
			i.Partnerships = append(i.Partnerships, current)
		}
		firstID, secondID = "", ""
	}
	for _, d := range deliveries {
		// The recorded position is before the delivery. An illegal ball and
		// its replacement share a position without sharing an event identity.
		pos := d.Over*6 + d.Ball
		if d.Runs == nil || d.BatRuns == nil || d.Extras == nil || d.Legal == nil || d.Wicket == nil {
			complete = false
			closePair("record_gap")
			continue
		}
		if pos != legal+1 {
			complete = false
		}
		runs += *d.Runs
		if *d.Legal {
			legal++
		}
		if *d.Wicket {
			wickets++
		}
		i.Points = append(i.Points, models.CricketPoint{ID: d.ID, Position: pos, LegalBalls: legal, Runs: runs, Wickets: wickets, Wicket: *d.Wicket})
		if len(i.Overs) == 0 || i.Overs[len(i.Overs)-1].Number != d.Over+1 {
			i.Overs = append(i.Overs, models.RecordedOver{Number: d.Over + 1})
		}
		over := &i.Overs[len(i.Overs)-1]
		over.Runs += *d.Runs
		if *d.Legal && *d.Runs == 0 {
			over.Outcomes.LegalDots++
		}
		if d.Boundary != nil && *d.Boundary > 0 {
			over.Outcomes.BatBoundaries++
		}
		switch {
		case *d.Wicket:
			over.Outcomes.Wicket++
		case !*d.Legal:
			over.Outcomes.Illegal++
		case *d.Runs == 0:
			over.Outcomes.Dot++
		case d.Boundary != nil && *d.Boundary > 0:
			over.Outcomes.Boundary++
		case d.Boundary == nil && (*d.BatRuns == 4 || *d.BatRuns == 6):
			over.Outcomes.Unclassified++
		default:
			over.Outcomes.InPlay++
		}
		if *d.Legal {
			over.LegalBalls++
		}
		if *d.Wicket {
			over.Wickets++
		}
		switch {
		case d.Boundary != nil && *d.Boundary > 0:
			i.Breakdown["boundary"] += *d.Boundary
			i.Breakdown["other_bat"] += *d.BatRuns - *d.Boundary
		case d.Boundary == nil && (*d.BatRuns == 4 || *d.BatRuns == 6):
			i.Breakdown["unclassified_bat"] += *d.BatRuns
		default:
			i.Breakdown["other_bat"] += *d.BatRuns
		}
		if *d.Extras != 0 {
			kind := "other_extras"
			if d.ExtraType != nil {
				switch *d.ExtraType {
				case "wide", "no_ball", "bye", "leg_bye":
					kind = *d.ExtraType
				}
			}
			if d.NoBallExtraType != nil && kind == "no_ball" {
				i.Breakdown[kind]++
				i.Breakdown[*d.NoBallExtraType] += *d.Extras - 1
			} else {
				i.Breakdown[kind] += *d.Extras
			}
		}
		if difference := *d.Runs - *d.BatRuns - *d.Extras; difference > 0 {
			i.Breakdown["unclassified_runs"] += difference
		}
		partner := ""
		if d.PartnerID != nil {
			partner = *d.PartnerID
		}
		if !((d.BatterID == firstID && partner == secondID) || (d.BatterID == secondID && partner == firstID)) {
			closePair("batters_changed")
			firstID, secondID = d.BatterID, partner
			current = models.Partnership{A: d.Batter, B: d.Partner}
		}
		if d.BatterID == firstID {
			current.ARuns += *d.BatRuns
		} else {
			current.BRuns += *d.BatRuns
		}
		current.Extras += *d.Extras
		current.Runs += *d.Runs
		if *d.Legal {
			current.LegalBalls++
		}
		if *d.Wicket {
			i.Falls = append(i.Falls, models.FallOfWicket{ID: d.ID, Player: d.OutPlayer, Dismissal: d.Dismissal, Over: d.Over, Ball: d.Ball, Score: intPointer(runs), Number: intPointer(wickets)})
			closePair("wicket")
		}
	}
	end := "last_recorded_delivery"
	if i.Status == "completed" {
		end = "innings_ended"
	}
	closePair(end)
	complete = complete && i.Score != nil && *i.Score == runs && i.Wickets != nil && *i.Wickets == wickets && i.LegalBalls != nil && *i.LegalBalls == legal
	switch {
	case complete:
		i.Coverage = "complete"
		for n := range i.Points {
			point := &i.Points[n]
			point.CurrentRate = cricketRate(point.Runs, point.LegalBalls)
			if i.Number == 2 && i.Target != nil && point.Runs < *i.Target && oversLimit > 0 {
				point.RequiredRate = cricketRate(*i.Target-point.Runs, oversLimit*6-point.LegalBalls)
			}
		}
	case len(deliveries) > 0:
		i.Coverage = "partial"
		for n := range i.Falls {
			i.Falls[n].Score = nil
			i.Falls[n].Number = nil
		}
	case i.Score != nil && (*i.Score > 0 || (i.Wickets != nil && *i.Wickets > 0) || (i.LegalBalls != nil && *i.LegalBalls > 0)):
		i.Coverage = "scorecard_only"
	default:
		i.Coverage = "none"
	}
}

func intPointer(value int) *int { return &value }
