package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/config"
	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/internal/emailauth"
	"github.com/Avi-0009/InstantWicket-backend/server"
	"github.com/Avi-0009/InstantWicket-backend/utils"
)

// shutdownGrace is how long in-flight requests get to finish once a
// termination signal arrives. Scoring writes run in short transactions, so a
// few seconds is plenty.
const shutdownGrace = 10 * time.Second

func main() {
	config.LoadConfig()
	if err := config.ValidateRuntime(); err != nil {
		log.Fatal(err)
	}

	// Fail fast rather than starting up with a broken signing key: tokens
	// signed with an empty secret are trivially forgeable.
	if err := utils.InitJWT(config.MustGetEnv("JWT_SECRET")); err != nil {
		log.Fatalf("invalid JWT configuration: %v", err)
	}

	emailOn, err := strconv.ParseBool(config.GetEnv("AUTH_EMAIL_ENABLED", "false"))
	if err != nil {
		log.Fatal("AUTH_EMAIL_ENABLED must be a boolean")
	}
	var authConfig emailauth.Config
	var authMailer emailauth.Mailer
	if emailOn {
		authConfig, authMailer, err = emailauth.FromEnvironment()
		if err != nil {
			log.Fatal(err)
		}
	}
	err = database.ConnectAndMigrate(
		config.MustGetEnv("DB_HOST"),
		config.MustGetEnv("DB_PORT"),
		config.MustGetEnv("DB_NAME"),
		config.MustGetEnv("DB_USER"),
		config.MustGetEnv("DB_PASSWORD"),
		database.SSLMode(config.GetEnv("DB_SSLMODE", "disable")),
	)
	if err != nil {
		log.Fatal(err)
	}

	mailContext, stopMail := context.WithCancel(context.Background())
	defer stopMail()
	var authService *emailauth.Service
	if emailOn {
		authService, err = emailauth.New(mailContext, database.DB, authConfig, authMailer)
		if err != nil {
			log.Fatal("unable to initialize email authentication")
		}
	}
	policyContext, stopPolicy := context.WithTimeout(context.Background(), 5*time.Second)
	err = emailauth.ConfigurePolicy(policyContext, database.DB, emailOn)
	stopPolicy()
	if err != nil {
		log.Fatal("unable to configure database email authentication policy")
	}
	srv := &http.Server{
		Addr:    net.JoinHostPort(config.GetEnv("LISTEN_HOST", ""), config.GetEnv("PORT", "8080")),
		Handler: server.NewRuntimeServer(authService),
		// Without these a single slow or stalled client can hold a
		// connection (and a DB conn behind it) open indefinitely.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil &&
			!errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server failed: %v", err)
		}
	}()

	// Drain in flight requests on Ctrl-C / container stop instead of
	// killing mid-transaction.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit
	log.Println("shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("forced shutdown: %v", err)
	}
	stopMail()
	if err := database.Close(); err != nil {
		log.Printf("error closing database: %v", err)
	}
	log.Println("stopped")
}
