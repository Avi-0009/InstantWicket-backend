package handler

import (
	"database/sql"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"github.com/Avi-0009/InstantWicket-backend/database/dbHelper"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/gin-gonic/gin"
)

// RecordBallHandler records a single delivery. Authorization (creator or
// umpire of the owning match) is handled by middleware.RequireMatchScorer.
func RecordBallHandler(c *gin.Context) {
	var input models.RecordBallRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid input: " + err.Error()})
		return
	}

	if err := validateBall(input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	receipt, err := dbHelper.RecordBallWithReceipt(c.Request.Context(), input)
	if err != nil {
		switch {
		case errors.Is(err, dbHelper.ErrInningsNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, dbHelper.ErrInningsNotOngoing),
			errors.Is(err, dbHelper.ErrInningsAllOut),
			errors.Is(err, dbHelper.ErrMatchNotOngoing),
			errors.Is(err, dbHelper.ErrStaleDelivery), errors.Is(err, dbHelper.ErrDeliveryRequestConflict),
			errors.Is(err, dbHelper.ErrInvalidAssignment), errors.Is(err, dbHelper.ErrWinningDeliveryWicket), errors.Is(err, dbHelper.ErrDismissalRestricted):
			// 409: the request was well formed, the innings just moved on.
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			log.Printf("RecordBall failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record ball"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Ball recorded successfully", "receipt": receipt})
}

// validateBall rejects deliveries the scoring maths cannot represent, before
// they reach the database and corrupt an innings total.
func validateBall(input models.RecordBallRequest) error { return dbHelper.ValidateBall(input) }

func GetLiveScoreboardHandler(c *gin.Context) {
	matchID := c.Param("match_id")
	if matchID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "match_id is required"})
		return
	}

	scoreboard, err := dbHelper.GetLiveScoreboard(matchID)
	if err != nil {
		log.Printf("GetLiveScoreboard(%s) failed: %v", matchID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch scoreboard"})
		return
	}

	// An empty object means "no innings underway yet", which the frontend
	// treats as a valid pre-match state.
	if scoreboard == nil {
		c.JSON(http.StatusOK, gin.H{})
		return
	}

	c.JSON(http.StatusOK, scoreboard)
}

func StartInningsHandler(c *gin.Context) {
	var req models.StartInningsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid input: " + err.Error()})
		return
	}

	if req.BattingTeamID == req.BowlingTeamID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "batting and bowling teams must differ"})
		return
	}
	if req.InningsNo < 1 || req.InningsNo > 2 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "innings_no must be 1 or 2"})
		return
	}

	inningsID, err := dbHelper.StartInnings(c.Request.Context(), req)
	if errors.Is(err, dbHelper.ErrMatchNotOngoing) || errors.Is(err, dbHelper.ErrInningsNotOngoing) || errors.Is(err, dbHelper.ErrInvalidAssignment) || errors.Is(err, dbHelper.ErrInningsAllOut) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		log.Printf("StartInnings failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start innings"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":  "Innings started successfully",
		"inningID": inningsID,
		// Older clients read innings_id; keep both keys populated.
		"innings_id": inningsID,
	})
}

func CompleteInningsHandler(c *gin.Context) {
	inningsID := c.Param("innings_id")
	if inningsID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "innings_id is required"})
		return
	}

	if err := dbHelper.CompleteInnings(c.Request.Context(), inningsID); err != nil {
		if errors.Is(err, dbHelper.ErrMatchNotOngoing) || errors.Is(err, dbHelper.ErrInningsNotOngoing) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		log.Printf("CompleteInnings(%s) failed: %v", inningsID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to complete innings"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Innings completed successfully"})
}

func GetScoreCardsHandler(c *gin.Context) {
	matchID := c.Param("match_id")
	if matchID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "match_id is required"})
		return
	}

	scorecard, err := dbHelper.GetMatchScorecard(matchID)
	if err != nil {
		log.Printf("GetMatchScorecard(%s) failed: %v", matchID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch scorecard"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"scorecard": scorecard})
}

func CompleteMatchHandler(c *gin.Context) {
	matchID := c.Param("match_id")
	if matchID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "match_id is required"})
		return
	}

	var input models.FinishMatchRequest
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&input); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid match result options"})
			return
		}
	}
	if err := dbHelper.CompleteMatch(c.Request.Context(), matchID, input); err != nil {
		if errors.Is(err, dbHelper.ErrMatchNotOngoing) || errors.Is(err, dbHelper.ErrUnfinishedMatch) || errors.Is(err, dbHelper.ErrInvalidAward) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		log.Printf("CompleteMatch(%s) failed: %v", matchID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to complete match"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Match completed successfully"})
}

func UndoBallHandler(c *gin.Context) {
	matchID := c.Param("match_id")
	if matchID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "match_id is required"})
		return
	}

	expected, supplied := c.GetQuery("expected_delivery_id")
	if supplied && expected == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expected_delivery_id cannot be empty"})
		return
	}
	err := dbHelper.UndoExpectedBall(c.Request.Context(), matchID, expected)
	if err != nil {
		if errors.Is(err, dbHelper.ErrStaleDelivery) {
			c.JSON(http.StatusConflict, gin.H{"error": "The last delivery changed. Check the updated score before undoing."})
			return
		}
		if errors.Is(err, dbHelper.ErrMatchNotOngoing) || errors.Is(err, dbHelper.ErrRetirementUndo) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, dbHelper.ErrNoBallsToUndo) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "No balls bowled yet in this innings"})
			return
		}
		log.Printf("UndoLastBall(%s) failed: %v", matchID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to undo ball"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Ball undone successfully"})
}

type analyticsID struct {
	ID string `uri:"match_id" binding:"required,uuid"`
}

func MatchAnalyticsHandler(c *gin.Context) {
	var match analyticsID
	if c.ShouldBindUri(&match) != nil {
		c.JSON(400, gin.H{"error": "Invalid match ID"})
		return
	}
	data, err := dbHelper.MatchAnalytics(c.Request.Context(), match.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(404, gin.H{"error": "Match not found"})
	case err != nil:
		c.JSON(500, gin.H{"error": "Match analytics unavailable"})
	default:
		c.JSON(200, gin.H{"innings": data})
	}
}

func MatchDeliveriesHandler(c *gin.Context) {
	var match analyticsID
	var query struct {
		Innings string `form:"innings_id" binding:"required,uuid"`
		Before  string `form:"before"`
		Limit   int    `form:"limit" binding:"omitempty,min=1,max=100"`
	}
	if c.ShouldBindUri(&match) != nil || c.ShouldBindQuery(&query) != nil {
		c.JSON(400, gin.H{"error": "Invalid innings or delivery page"})
		return
	}
	var before *int64
	if query.Before != "" {
		parsed, err := strconv.ParseInt(query.Before, 10, 64)
		if err != nil || parsed < 1 {
			c.JSON(400, gin.H{"error": "Invalid delivery cursor"})
			return
		}
		before = &parsed
	}
	if query.Limit == 0 {
		query.Limit = 36
	}
	data, err := dbHelper.MatchDeliveryPage(c.Request.Context(), match.ID, query.Innings, before, query.Limit)
	if err != nil {
		c.JSON(500, gin.H{"error": "Deliveries unavailable"})
		return
	}
	c.JSON(200, data)
}

func DeliveryReceiptHandler(c *gin.Context) {
	var ids struct {
		Innings string `uri:"innings_id" binding:"required,uuid"`
		Request string `uri:"request_id" binding:"required,uuid"`
	}
	if c.ShouldBindUri(&ids) != nil {
		c.JSON(400, gin.H{"error": "Invalid delivery request"})
		return
	}
	receipt, err := dbHelper.GetDeliveryReceipt(c.Request.Context(), ids.Innings, ids.Request)
	c.Header("Cache-Control", "no-store")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(404, gin.H{"error": "Delivery request has not been recorded"})
	case err != nil:
		c.JSON(500, gin.H{"error": "Delivery request unavailable"})
	default:
		c.JSON(200, receipt)
	}
}

func SetRetirementHandler(c *gin.Context) {
	var input struct {
		PlayerID         string `json:"player_id" binding:"required,uuid"`
		Return           bool   `json:"return"`
		ExpectedSequence int64  `json:"expected_delivery_sequence" binding:"min=0"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "choose an eligible batter"})
		return
	}
	err := dbHelper.SetRetirement(c.Request.Context(), c.Param("innings_id"), input.PlayerID, input.Return, input.ExpectedSequence)
	if err != nil {
		if errors.Is(err, dbHelper.ErrInvalidAssignment) || errors.Is(err, dbHelper.ErrInningsNotOngoing) || errors.Is(err, dbHelper.ErrMatchNotOngoing) || errors.Is(err, dbHelper.ErrStaleDelivery) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		} else {
			log.Print("retirement transaction failed")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "retirement could not be saved"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "player availability updated"})
}
