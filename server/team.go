package server

import (
	"github.com/Avi-0009/InstantWicket-backend/handler"
	"github.com/Avi-0009/InstantWicket-backend/middleware"

	"github.com/gin-gonic/gin"
)

func TeamRoutes(r *gin.Engine) {
	team := r.Group("/v1/teams")
	{
		team.GET("", handler.GetTeams)
		team.GET("/:team_id", handler.GetTeam)
		team.GET("/:team_id/players", handler.GetTeamPlayersHandler)
	}

	protected := team.Group("", middleware.AuthMiddleware())
	{
		// Ownership is enforced inside UpdateTeam: any logged-in user could
		// previously rename any team in the database.
		protected.PUT("/:team_id", handler.UpdateTeam)
	}
}
