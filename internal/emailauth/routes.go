package emailauth

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

// Policy prevents an AUTH-03 instance from reopening the transitional login
// after any AUTH-03 instance has activated verified-email enforcement.
func ConfigurePolicy(ctx context.Context, db *sqlx.DB, enabled bool) error {
	if enabled {
		_, err := db.ExecContext(ctx, "UPDATE auth_email_policy SET enforced_at=COALESCE(enforced_at, now()) WHERE singleton")
		return err
	}
	active, err := Enforced(ctx, db)
	if err == nil && active {
		return errors.New("verified email enforcement cannot be turned off")
	}
	return err
}

func Enforced(ctx context.Context, db *sqlx.DB) (bool, error) {
	var active bool
	err := db.GetContext(ctx, &active, "SELECT enforced_at IS NOT NULL FROM auth_email_policy WHERE singleton")
	return active, err
}

func (s *Service) Routes(auth *gin.RouterGroup) {
	auth.POST("/register", s.registerHTTP)
	auth.POST("/login", s.loginHTTP)
	auth.POST("/challenges/verify", s.verifyHTTP)
	auth.POST("/challenges/resend", s.resendHTTP)
	auth.POST("/recovery/request", s.recoverHTTP)
	auth.POST("/recovery/complete", s.resetHTTP)
}

func (s *Service) Me(c *gin.Context) {
	var a account
	err := s.db.GetContext(c.Request.Context(), &a, "SELECT "+accountCols+" FROM users WHERE id=$1 AND archived_at IS NULL",
		c.GetString("userID"))
	if err != nil {
		unavailable(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": viewer(a)})
}

func unavailable(c *gin.Context) {
	log.Print("email authentication operation failed")
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Authentication is temporarily unavailable."})
}

func invalid(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"error": message})
}

func generic(c *gin.Context, response ChallengeResponse, err error) {
	switch {
	case errors.Is(err, errInvalid):
		invalid(c, http.StatusBadRequest, "Check the details or start again.")
	case errors.Is(err, errThrottled):
		invalid(c, http.StatusTooManyRequests, "Please wait before requesting another code.")
	case err != nil:
		unavailable(c)
	default:
		c.JSON(http.StatusAccepted, response)
	}
}

func (s *Service) registerHTTP(c *gin.Context) {
	var in struct {
		Name     string `json:"name"`
		Phone    string `json:"phone_no"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&in) != nil {
		generic(c, ChallengeResponse{}, errInvalid)
		return
	}
	response, err := s.startRegistration(c.Request.Context(), in.Name, in.Phone, in.Email, in.Password, requesterBucket(c.ClientIP()))
	generic(c, response, err)
}

func (s *Service) loginHTTP(c *gin.Context) {
	var in struct {
		Identifier string `json:"identifier"`
		Phone      string `json:"phone_no"`
		Password   string `json:"password"`
	}
	if c.ShouldBindJSON(&in) != nil {
		invalid(c, http.StatusUnauthorized, "Invalid credentials or too many attempts.")
		return
	}
	if in.Identifier == "" {
		in.Identifier = in.Phone
	}
	session, err := s.login(c.Request.Context(), in.Identifier, in.Password, requesterBucket(c.ClientIP()))
	switch {
	case errors.Is(err, errInvalid):
		invalid(c, http.StatusUnauthorized, "Invalid credentials or too many attempts.")
	case err != nil:
		unavailable(c)
	default:
		c.JSON(http.StatusOK, session)
	}
}

type challengeInput struct {
	ID      string `json:"challenge_id"`
	Token   string `json:"challenge_token"`
	Code    string `json:"code"`
	Purpose string `json:"purpose"`
}

func (s *Service) resendHTTP(c *gin.Context) {
	var in challengeInput
	if c.ShouldBindJSON(&in) != nil {
		generic(c, ChallengeResponse{}, errInvalid)
		return
	}
	response, err := s.resend(c.Request.Context(), in.ID, in.Token, requesterBucket(c.ClientIP()))
	generic(c, response, err)
}

func (s *Service) verifyHTTP(c *gin.Context) {
	var in challengeInput
	if c.ShouldBindJSON(&in) != nil {
		invalid(c, 400, "Code invalid or expired.")
		return
	}
	response, err := s.verify(c.Request.Context(), in.ID, in.Token, in.Purpose, in.Code, requesterBucket(c.ClientIP()))
	if errors.Is(err, errInvalid) {
		invalid(c, 400, "Code invalid or expired.")
		return
	}
	if err != nil {
		unavailable(c)
		return
	}
	c.JSON(http.StatusOK, response)
}

func (s *Service) recoverHTTP(c *gin.Context) {
	// Keep provider latency outside the request. A response floor narrows
	// the remaining lookup/write timing difference for non-existent users.
	start := time.Now()
	var in struct {
		Email string `json:"email"`
	}
	if c.ShouldBindJSON(&in) != nil {
		in.Email = ""
	}
	response, err := s.startRecovery(c.Request.Context(), in.Email, requesterBucket(c.ClientIP()))
	timer := time.NewTimer(max(0, 250*time.Millisecond-time.Since(start)))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-c.Request.Context().Done():
		return
	}
	if err != nil {
		log.Print("email recovery request processing failed")
	}
	if response.ID == "" || response.Token == "" {
		unavailable(c)
		return
	}
	c.JSON(http.StatusAccepted, response)
}

func (s *Service) resetHTTP(c *gin.Context) {
	var in struct {
		Grant    string `json:"reset_grant"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&in) != nil {
		invalid(c, 400, "Reset request invalid or expired.")
		return
	}
	err := s.reset(c.Request.Context(), in.Grant, in.Password, requesterBucket(c.ClientIP()))
	if errors.Is(err, errInvalid) {
		invalid(c, 400, "Reset request invalid or expired.")
		return
	}
	if err != nil {
		unavailable(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Password changed. Sign in with your new password."})
}
