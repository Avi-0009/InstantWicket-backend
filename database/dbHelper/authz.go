package dbHelper

import (
	"database/sql"
	"errors"

	"github.com/Avi-0009/InstantWicket-backend/database"
)

// CanUserScoreMatch reports whether userID may mutate this match's score.
// Only the person who set the match up and the nominated umpire qualify.
func CanUserScoreMatch(matchID, userID string) (bool, error) {
	var allowed bool

	query := `
		SELECT COALESCE(m.created_by = $2 OR m.umpire_id = $2, FALSE)
		FROM matches m
		WHERE m.id = $1`

	err := database.DB.Get(&allowed, query, matchID, userID)
	if err != nil {
		return false, err
	}
	return allowed, nil
}

// GetMatchIDByInningsID resolves an innings to its parent match so scoring
// endpoints that only receive an innings_id can still be authorized.
func GetMatchIDByInningsID(inningsID string) (string, error) {
	if inningsID == "" {
		return "", errors.New("innings_id is required")
	}

	var matchID string
	err := database.DB.Get(&matchID,
		`SELECT match_id FROM innings WHERE id = $1`, inningsID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("innings not found")
	}
	return matchID, err
}

// IsTeamOwner reports whether userID created the team, used to gate renames.
func IsTeamOwner(teamID, userID string) (bool, error) {
	var owns bool
	err := database.DB.Get(&owns,
		`SELECT (created_by = $2) FROM teams WHERE id = $1`, teamID, userID)
	if err != nil {
		return false, err
	}
	return owns, nil
}
