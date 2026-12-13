package handler

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/Avi-0009/InstantWicket-backend/database/dbHelper"
	"github.com/Avi-0009/InstantWicket-backend/models"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
)

// defaultPlayerMatchLimit bounds the match history returned for a profile.
const (
	defaultPlayerMatchLimit = 20
	maxPlayerMatchLimit     = 100
)

func AddGuest(c *gin.Context) {
	var input models.AddGuestPlayer
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	playerID, err := dbHelper.AddGuest(c.Request.Context(), input.Name, input.PhoneNo)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusConflict, gin.H{"error": "search for the existing player to add them"})
		return
	}
	if err != nil {
		log.Print("AddGuest failed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add guest"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"message":   "Player stats added successfully",
		"player_id": playerID,
		"name":      input.Name,
	})
}

func GetPlayerStats(c *gin.Context) {
	playerID := c.Param("player_id")
	if playerID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Player ID is required"})
		return
	}

	playerStats, err := dbHelper.GetPlayerStatsByPlayerID(playerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Player stats not found"})
			return
		}
		log.Printf("GetPlayerStats(%s) failed: %v", playerID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch player stats"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"player_stats": playerStats})
}

// GetPlayerMatches returns a player's match history with their per-match
// figures, replacing the client-side loop that requested one scorecard per
// match just to discover which ones the player featured in.
func GetPlayerMatches(c *gin.Context) {
	playerID := c.Param("player_id")
	var id pgtype.UUID
	if err := id.Scan(playerID); err != nil || !id.Valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid player ID"})
		return
	}

	page, limit, valid := parseListPage(c, defaultPlayerMatchLimit, maxPlayerMatchLimit)
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid page or limit"})
		return
	}

	matches, err := dbHelper.GetPlayerMatches(c.Request.Context(), id.String(), limit, (page-1)*limit)
	if err != nil {
		log.Println("GetPlayerMatches query failed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch player matches"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"matches": matches})
}

func GetAllPlayerStats(c *gin.Context) {
	playerStats, err := dbHelper.GetAllPlayersStats()

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch player stats"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"player_stats": playerStats})
}

func UpdatePlayerStats(c *gin.Context) {
	userID := c.GetString("userID")
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	var id pgtype.UUID
	if err := id.Scan(c.Param("player_id")); err != nil || !id.Valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid player ID"})
		return
	}

	var input models.UpdatePlayerStats
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid input"})
		return
	}

	updated, err := dbHelper.UpdatePlayerStats(userID, id.String(), input.BattingStyle, input.BowlingStyle)
	if err != nil {
		log.Println("UpdatePlayerStats query failed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update player stats"})
		return
	}
	if !updated {
		c.JSON(http.StatusForbidden, gin.H{"error": "You can only edit your own player profile"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Player stats updated successfully"})
}

func SearchPlayerStats(c *gin.Context) {

	query := strings.TrimSpace(c.Query("q"))

	if query == "" || len(query) > 120 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "query must be between 1 and 120 bytes",
		})
		return
	}

	page, limit, valid := parseListPage(c, 10, 40)
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid page or limit"})
		return
	}
	players, err := dbHelper.SearchPlayerStats(c.Request.Context(), query, c.GetString("userID") != "", limit+1, (page-1)*limit)
	if err != nil {
		log.Printf("SearchPlayerStats failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Search failed"})
		return
	}

	hasMore := len(players) > limit
	if hasMore {
		players = players[:limit]
	}
	c.JSON(http.StatusOK, gin.H{"players": players, "page": page, "limit": limit, "has_more": hasMore})
}
