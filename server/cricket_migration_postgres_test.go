package server

import (
	"testing"

	"github.com/jmoiron/sqlx"
)

func TestPostgreSQLUpgradeFrom12(t *testing.T) {
	var delivery string
	db := testDatabaseWithMigrationFixture(t, "00012_delivery_analytics.up.sql", func(v12 *sqlx.DB) {
		match, batting, bowler, _, a, b, _ := scoringFixture(t, v12, "860000031")
		var innings string
		mustGet(t, v12, &innings, "INSERT INTO innings(match_id,innings_no,batting_team_id,bowling_team_id,total_runs,legal_balls) VALUES($1,1,$2,$3,4,1) RETURNING id", match, a, b)
		mustGet(t, v12, &delivery, "INSERT INTO balls(innings_id,over_number,ball_number,striker_id,bowler_id,runs_from_bat,total_runs) VALUES($1,0,1,$2,$3,4,4) RETURNING id", innings, batting, bowler)
	})
	var actual struct {
		Runs         int     `db:"total_runs"`
		Result       *string `db:"result_type"`
		Supplemental *string `db:"no_ball_extra_type"`
	}
	mustGet(t, db, &actual, `SELECT b.total_runs,b.no_ball_extra_type,m.result_type FROM balls b
 JOIN innings i ON i.id=b.innings_id JOIN matches m ON m.id=i.match_id WHERE b.id=$1`, delivery)
	if actual.Runs != 4 || actual.Result != nil || actual.Supplemental != nil {
		t.Fatal("version 13 rewrote a version 12 delivery or inferred results")
	}
}
