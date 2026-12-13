package server

import (
	"github.com/Avi-0009/InstantWicket-backend/handler"
	"github.com/Avi-0009/InstantWicket-backend/middleware"
	"github.com/gin-gonic/gin"
)

func ScoringRoutes(r *gin.Engine) {
	scoring := r.Group("/v1/scoring")
	{
		scoring.GET("/live/:match_id", handler.GetLiveScoreboardHandler)
		scoring.GET("/scorecard/:match_id", handler.GetScoreCardsHandler)
		scoring.GET("/analytics/:match_id", handler.MatchAnalyticsHandler)
		scoring.GET("/deliveries/:match_id", handler.MatchDeliveriesHandler)
	}

	// Every mutation below is gated twice: authenticated, then checked
	// against the match's creator/umpire. Previously any logged-in user
	// could score, undo, or finish anyone else's match.
	protected := scoring.Group("", middleware.AuthMiddleware())
	{
		protected.POST("/start",
			middleware.RequireMatchScorer(middleware.MatchIDFromBody()),
			handler.StartInningsHandler)

		protected.GET("/innings/:innings_id/requests/:request_id", middleware.RequireMatchScorer(middleware.MatchIDFromInningsParam("innings_id")), handler.DeliveryReceiptHandler)
		protected.POST("/ball",
			middleware.RequireMatchScorer(middleware.MatchIDFromInningsBody()),
			handler.RecordBallHandler)

		protected.POST("/innings/:innings_id/retirement",
			middleware.RequireMatchScorer(middleware.MatchIDFromInningsParam("innings_id")), handler.SetRetirementHandler)
		protected.POST("/innings/:innings_id/complete",
			middleware.RequireMatchScorer(middleware.MatchIDFromInningsParam("innings_id")),
			handler.CompleteInningsHandler)

		protected.POST("/match/:match_id/complete",
			middleware.RequireMatchScorer(middleware.MatchIDFromParam("match_id")),
			handler.CompleteMatchHandler)

		protected.POST("/undo/:match_id",
			middleware.RequireMatchScorer(middleware.MatchIDFromParam("match_id")),
			handler.UndoBallHandler)
	}
}
