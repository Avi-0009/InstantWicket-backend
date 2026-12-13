package middleware

import (
	"net/http"
	"strings"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/Avi-0009/InstantWicket-backend/utils"
	"github.com/gin-gonic/gin"
)

func AuthMiddleware() gin.HandlerFunc {

	return func(c *gin.Context) {

		authHeader := c.GetHeader("Authorization")

		if authHeader == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Authorization header missing",
			})
			c.Abort()
			return
		}

		if !strings.HasPrefix(authHeader, "Bearer ") {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid authorization format",
			})
			c.Abort()
			return
		}

		tokenString := strings.TrimPrefix(authHeader, "Bearer ")

		if tokenString == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Token missing",
			})
			c.Abort()
			return
		}

		claims, err := utils.ValidateToken(tokenString)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid token"})
			c.Abort()
			return
		}

		var session models.Session

		query := `SELECT s.id, s.user_id FROM user_sessions s
			JOIN users u ON u.id = s.user_id
			WHERE s.id = $1 AND s.user_id = $2 AND s.archived_at IS NULL
			  AND s.expires_at > NOW() AND u.archived_at IS NULL`
		if c.GetBool("emailAuthRequired") {
			query += ` AND u.email_verified_at IS NOT NULL AND s.auth_version = u.auth_version`
		} else if c.GetBool("emailAuthSchema") {
			query += ` AND EXISTS (SELECT 1 FROM auth_email_policy WHERE singleton AND enforced_at IS NULL)`
		}
		err = database.DB.GetContext(c.Request.Context(), &session, query, claims.SessionID, claims.UserID)

		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Session expired or logged out"})
			c.Abort()
			return
		}

		c.Set("userID", session.UserID)
		c.Set("sessionID", session.ID)

		c.Next()
	}
}
