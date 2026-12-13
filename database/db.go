package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"

	_ "github.com/golang-migrate/migrate/v4/source/file"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/jmoiron/sqlx"
)

var DB *sqlx.DB

const SSLModeDisable SSLMode = "disable"

type SSLMode string

func ConnectAndMigrate(
	host,
	port,
	databaseName,
	user,
	password string,
	sslMode SSLMode,
) error {

	connection := url.URL{
		Scheme: "postgres", Host: net.JoinHostPort(host, port),
		Path: "/" + databaseName, User: url.UserPassword(user, password),
	}
	connection.RawQuery = url.Values{
		"sslmode": {string(sslMode)}, "connect_timeout": {"5"},
	}.Encode()

	db, err := sqlx.Open("pgx", connection.String())

	if err != nil {
		return errors.New("invalid database connection configuration")
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(25)
	db.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = db.PingContext(ctx)

	if err != nil {
		_ = db.Close()
		return errors.New("database ping failed, check connectivity and configuration")
	}

	log.Println("Database connected successfully")

	if err := migrateUp(db); err != nil {
		_ = db.Close()
		return errors.New("database migration failed, check the migration state in the isolated environment")
	}
	DB = db
	return nil
}

// Close releases the pool on shutdown.
func Close() error {
	if DB == nil {
		return nil
	}
	return DB.Close()
}

func migrateUp(db *sqlx.DB) error {

	log.Println("Starting database migrations...")

	driver, err := postgres.WithInstance(
		db.DB,
		&postgres.Config{},
	)

	if err != nil {
		return fmt.Errorf(
			"failed to create migration driver: %w",
			err,
		)
	}

	m, err := migrate.NewWithDatabaseInstance(
		"file://database/migrations",
		"postgres",
		driver,
	)

	if err != nil {
		return err
	}

	err = m.Up()

	if err != nil {

		if errors.Is(err, migrate.ErrNoChange) {

			log.Println("No new migrations to apply")

			return nil
		}

		return fmt.Errorf(
			"migration failed: %w",
			err,
		)
	}

	log.Println("Migrations applied successfully")

	return nil
}

func WithTransaction(
	ctx context.Context,
	fn func(*sqlx.Tx) error,
) error {

	tx, err := DB.BeginTxx(ctx, nil)

	if err != nil {
		return fmt.Errorf(
			"failed to begin transaction: %w",
			err,
		)
	}

	defer func() {

		if p := recover(); p != nil {

			_ = tx.Rollback()

			panic(p)
		}
	}()

	err = fn(tx)

	if err != nil {

		_ = tx.Rollback()

		return err
	}

	return tx.Commit()
}
