package server

import (
	"io"
	"log"
	"net/http"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/config"
	"github.com/Avi-0009/InstantWicket-backend/handler"
	"github.com/Avi-0009/InstantWicket-backend/internal/emailauth"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// maxRequestBody caps incoming payloads. The largest legitimate request is a
// match creation with two full squads, comfortably under this.
const maxRequestBody = 1 << 20 // 1 MiB

func NewServer() *gin.Engine {
	return newServer(nil, false)
}

func NewRuntimeServer(auth *emailauth.Service) *gin.Engine {
	return newServer(auth, true)
}

func newServer(auth *emailauth.Service, emailSchema bool) *gin.Engine {
	if config.GetEnvBool("GIN_RELEASE", false) {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{SkipQueryString: true}), gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		log.Print("unexpected HTTP handler failure")
		c.AbortWithStatus(http.StatusInternalServerError)
	}))

	// Gin trusts all proxies by default, which would let any client spoof
	// its IP via X-Forwarded-For and walk straight past any IP-based limit.
	trustedProxies := config.GetEnvList("TRUSTED_PROXIES", nil)
	if err := r.SetTrustedProxies(trustedProxies); err != nil {
		panic("TRUSTED_PROXIES contains an invalid address or CIDR")
	}
	if len(trustedProxies) == 0 && config.GetEnvBool("GIN_RELEASE", false) {
		// Deployments on Render/Vercel/nginx sit behind a proxy, so ClientIP
		// reports the proxy for every request. The auth limiter keys on the
		// account rather than the IP precisely so this is not a lockout, but
		// any IP-derived signal (logs included) will be wrong until this is set.
		log.Println(
			"warning: TRUSTED_PROXIES is unset in release mode; " +
				"client IPs will report as the proxy address")
	}

	r.Use(func(c *gin.Context) {
		c.Set("emailAuthSchema", emailSchema)
		c.Set("emailAuthRequired", auth != nil)
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRequestBody)
		c.Next()
	})

	r.Use(cors.New(cors.Config{
		AllowOrigins: corsOrigins(),
		AllowMethods: []string{
			"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS",
		},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders: []string{"Content-Length"},
		MaxAge:        12 * time.Hour,
	}))

	r.GET("/api/ping", handler.PingHandler)
	r.GET("/v1/ping", handler.PingHandler)
	r.GET("/v1/health", handler.ReadinessHandler)

	userRoutes(r, auth, emailSchema)
	PlayerStatsRoutes(r)
	MatchRoutes(r)
	TeamRoutes(r)
	ScoringRoutes(r)
	return r
}

// corsOrigins prefers the comma-separated CORS_ORIGINS list, falling back to
// the older single-value LOCAL_URL/FRONTEND_URL pair so existing .env files
// keep working.
func corsOrigins() []string {
	fallback := []string{
		config.GetEnv("LOCAL_URL", "http://localhost:5173"),
	}
	if frontend := config.GetEnv("FRONTEND_URL", ""); frontend != "" {
		fallback = append(fallback, frontend)
	}
	return config.GetEnvList("CORS_ORIGINS", fallback)
}
