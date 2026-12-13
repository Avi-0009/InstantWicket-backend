package server

import (
	"net/http"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/handler"
	"github.com/Avi-0009/InstantWicket-backend/internal/emailauth"
	"github.com/Avi-0009/InstantWicket-backend/middleware"
	"github.com/gin-gonic/gin"
)

func userRoutes(r *gin.Engine, auth *emailauth.Service, emailSchema bool) {
	user := r.Group("/v1/auth")
	user.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		c.Next()
	})

	user.GET("/config", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"email_auth": auth != nil})
	})
	if auth != nil {
		auth.Routes(user)
		user.GET("/profile", middleware.AuthMiddleware(), auth.Me)
	} else {
		authLimiter := middleware.NewRateLimit(10, time.Minute).FailuresByAccount()
		legacy := func(c *gin.Context) {
			if emailSchema {
				enforcing, err := emailauth.Enforced(c.Request.Context(), database.DB)
				if err != nil || enforcing {
					c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Authentication is temporarily unavailable."})
					return
				}
			}
			c.Next()
		}
		user.POST("/register", legacy, authLimiter, handler.Register)
		user.POST("/login", legacy, authLimiter, handler.LoginUser)
	}

	user.PUT("/reset-password", passwordRecoveryUnavailable)
	user.POST("/logout", middleware.AuthMiddleware(), handler.LogoutUser)
	user.PUT("/profile", middleware.AuthMiddleware(), handler.UpdateUserProfile)
}

func passwordRecoveryUnavailable(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Password recovery is temporarily unavailable."})
}
