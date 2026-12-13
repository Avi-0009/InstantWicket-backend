package middleware

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/Avi-0009/InstantWicket-backend/database/dbHelper"
	"github.com/gin-gonic/gin"
)

// RequireMatchScorer rejects anyone who is not the match creator or the
// assigned umpire. Without it any logged-in user could record balls on, undo,
// or complete a stranger's match — the frontend hid those buttons but the API
// never checked.
//
// matchIDFrom lets callers point at whichever part of the request carries the
// match: a URL param, or a body field resolved via the innings.
func RequireMatchScorer(matchIDFrom func(*gin.Context) (string, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := c.GetString("userID")
		if userID == "" {
			abort(c, http.StatusUnauthorized, "unauthorized")
			return
		}

		matchID, err := matchIDFrom(c)
		if err != nil {
			abort(c, http.StatusBadRequest, err.Error())
			return
		}
		if matchID == "" {
			abort(c, http.StatusBadRequest, "match_id is required")
			return
		}

		allowed, err := dbHelper.CanUserScoreMatch(matchID, userID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				abort(c, http.StatusNotFound, "match not found")
				return
			}
			abort(c, http.StatusInternalServerError, "failed to verify match access")
			return
		}
		if !allowed {
			abort(c, http.StatusForbidden,
				"only the match creator or umpire can update this match")
			return
		}

		c.Set("matchID", matchID)
		c.Next()
	}
}

// MatchIDFromParam reads the match id straight off the URL.
func MatchIDFromParam(name string) func(*gin.Context) (string, error) {
	return func(c *gin.Context) (string, error) {
		return c.Param(name), nil
	}
}

// MatchIDFromInningsParam resolves :innings_id to its owning match.
func MatchIDFromInningsParam(name string) func(*gin.Context) (string, error) {
	return func(c *gin.Context) (string, error) {
		return dbHelper.GetMatchIDByInningsID(c.Param(name))
	}
}

// MatchIDFromInningsBody resolves the innings_id in a JSON body to its match.
// The body is buffered back so the handler can still bind it.
func MatchIDFromInningsBody() func(*gin.Context) (string, error) {
	return func(c *gin.Context) (string, error) {
		var body struct {
			InningsID string `json:"innings_id"`
			MatchID   string `json:"match_id"`
		}
		if err := bindAndRestore(c, &body); err != nil {
			return "", errors.New("invalid request body")
		}
		if body.InningsID == "" {
			return body.MatchID, nil
		}
		return dbHelper.GetMatchIDByInningsID(body.InningsID)
	}
}

// MatchIDFromBody reads match_id out of a JSON body, restoring it for the
// handler afterwards.
func MatchIDFromBody() func(*gin.Context) (string, error) {
	return func(c *gin.Context) (string, error) {
		var body struct {
			MatchID string `json:"match_id"`
		}
		if err := bindAndRestore(c, &body); err != nil {
			return "", errors.New("invalid request body")
		}
		return body.MatchID, nil
	}
}

func abort(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": message})
}
