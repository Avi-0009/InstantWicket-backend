package server

import (
	"github.com/Avi-0009/InstantWicket-backend/handler"
	"github.com/Avi-0009/InstantWicket-backend/middleware"
	"github.com/gin-gonic/gin"
)

func PlayerStatsRoutes(r *gin.Engine) {
	playerStats := r.Group("/v1/player_stats")
	authenticate := middleware.AuthMiddleware()
	{
		playerStats.GET("/search", func(c *gin.Context) {
			if c.GetHeader("Authorization") != "" {
				authenticate(c)
				return
			}
			c.Next()
		}, handler.SearchPlayerStats)
		playerStats.GET("", handler.GetAllPlayerStats)
		playerStats.GET("/:player_id", handler.GetPlayerStats)

		// Replaces the frontend's fan-out of one scorecard request per
		// match when rendering a player profile.
		playerStats.GET("/:player_id/matches", handler.GetPlayerMatches)
	}

	protected := playerStats.Group("", middleware.AuthMiddleware())
	{
		protected.PUT("/:player_id", handler.UpdatePlayerStats)
		protected.POST("/guest", handler.AddGuest)
	}
}
