package handler

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/database/dbHelper"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

// maxMatchPageSize bounds the list endpoint so a client cannot ask for the
// whole table in one request.
const maxMatchPageSize = 50
const maxListPage = 10000

func parseListPage(c *gin.Context, defaultLimit, maxLimit int) (page, limit int, valid bool) {
	page, pageErr := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(defaultLimit)))
	return page, limit, pageErr == nil && limitErr == nil &&
		page >= 1 && page <= maxListPage && limit >= 1 && limit <= maxLimit
}

func CreateMatch(c *gin.Context) {
	userID := c.GetString("userID")
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	var input models.StartLiveMatchRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid input"})
		return
	}

	var finalMatchID string

	err := database.WithTransaction(c.Request.Context(), func(tx *sqlx.Tx) error {
		teamAID, err := dbHelper.CreateTeam(tx, input.TeamAName, userID)
		if err != nil {
			return err
		}

		teamBID, err := dbHelper.CreateTeam(tx, input.TeamBName, userID)
		if err != nil {
			return err
		}

		tossWinnerTeamID := teamAID
		if input.TossWinner == "B" {
			tossWinnerTeamID = teamBID
		}

		matchInput := models.CreateMatch{
			TeamAID:           teamAID,
			TeamBID:           teamBID,
			TossWinnerTeamID:  tossWinnerTeamID,
			TossDecision:      input.TossDecision,
			AllowCommonPlayer: input.AllowCommonPlayer,
			AllowSoloBatting:  input.AllowSoloBatting,
			OversLimit:        input.OversLimit,
			UmpireID:          input.UmpireID,
		}

		matchID, err := dbHelper.CreateMatch(tx, matchInput, input.TeamAPlayers, input.TeamBPlayers, userID)
		if err != nil {
			return err
		}
		finalMatchID = matchID
		return nil
	})

	if err != nil {
		log.Printf("CreateMatch failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create match"})
		return
	}

	// Fetch the fully created match to return to the frontend
	match, err := dbHelper.GetMatchByID(finalMatchID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Match created but failed to fetch details"})
		return
	}

	// Fetch all players assigned to this match
	players, err := dbHelper.GetMatchPlayers(finalMatchID)
	if err != nil {
		log.Printf("GetMatchPlayers(%s) failed: %v", finalMatchID, err)
	}

	// Initialize as empty arrays so they serialize to [] in JSON instead of null
	match.TeamAPlayers = []models.MatchPlayer{}
	match.TeamBPlayers = []models.MatchPlayer{}

	// Sort the players into their teams
	for _, p := range players {
		if p.TeamID == match.TeamAID {
			match.TeamAPlayers = append(match.TeamAPlayers, p)
		} else if p.TeamID == match.TeamBID {
			match.TeamBPlayers = append(match.TeamBPlayers, p)
		}
	}

	c.JSON(http.StatusCreated, gin.H{
		"message": "Match and Teams created successfully",
		"match":   match,
	})
}

func GetMatches(c *gin.Context) {
	listMatches(c, nil)
}

func GetMyMatches(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id := c.GetString("userID")
	if id == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	listMatches(c, &id)
}

func listMatches(c *gin.Context, userID *string) {
	page, limit, valid := parseListPage(c, 10, maxMatchPageSize)
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid page or limit"})
		return
	}
	offset := (page - 1) * limit

	// Empty status means "all". Anything else must be a real status so a
	// typo returns nothing rather than silently listing every match.
	status := c.Query("status")
	switch status {
	case "", "ongoing", "completed", "abandoned":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid status filter"})
		return
	}

	matches, total, err := dbHelper.GetMatches(c.Request.Context(), limit, offset, status, userID)
	if err != nil {
		log.Printf("GetMatches failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch matches"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"matches":  matches,
		"page":     page,
		"limit":    limit,
		"total":    total,
		"has_more": offset+len(matches) < total,
	})
}

func GetMatchByID(c *gin.Context) {
	matchID := c.Param("match_id")
	if matchID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "match_id is required"})
		return
	}
	match, err := dbHelper.GetMatchByID(matchID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "match not found"})
			return
		}
		log.Printf("GetMatchByID(%s) failed: %v", matchID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch match"})
		return
	}

	players, err := dbHelper.GetMatchPlayers(matchID)
	if err != nil {
		log.Printf("GetMatchPlayers(%s) failed: %v", matchID, err)
	}
	match.TeamAPlayers = make([]models.MatchPlayer, 0)
	match.TeamBPlayers = make([]models.MatchPlayer, 0)

	for _, p := range players {
		if p.TeamID == match.TeamAID {
			match.TeamAPlayers = append(match.TeamAPlayers, p)
		} else if p.TeamID == match.TeamBID {
			match.TeamBPlayers = append(match.TeamBPlayers, p)
		}
	}
	c.JSON(http.StatusOK, gin.H{"match": match})
}

func GetMatchPlayersHandler(c *gin.Context) {
	matchID := c.Param("match_id")
	if matchID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "match_id is required"})
		return
	}
	players, err := dbHelper.GetMatchPlayers(matchID)
	if err != nil {
		log.Printf("GetMatchPlayers(%s) failed: %v", matchID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch match players"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"players": players})

}
