package database

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/XSAM/otelsql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"go.opentelemetry.io/otel/attribute"
)

var db *sqlx.DB

func ConnectToPostgresDB() *sqlx.DB {
	dbUser := os.Getenv("DB_USER")
	dbName := os.Getenv("DB_NAME")
	dbPassword := os.Getenv("DB_PASSWORD")
	dbPort := os.Getenv("DB_PORT")
	dbHost := os.Getenv("DB_HOST")
	dbSSLMode := os.Getenv("DB_SSL_MODE")

	connectionString := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s", dbUser, dbPassword, dbHost, dbPort, dbName, dbSSLMode)

	var err error
	driverName, err := otelsql.Register("pgx", otelsql.WithAttributes(attribute.String("db.system", "postgresql"), attribute.String("db.namespace", dbName)))
	if err != nil {
		panic(err)
	}
	db, err = sqlx.Connect(driverName, connectionString)
	if err != nil {
		panic(err)
	}

	// Keep the application pool below PostgreSQL's server connection limit.
	// These settings are deliberately independent from MAX_CONNECTIONS, which
	// controls the HTTP rate limiter rather than database concurrency.
	db.SetMaxOpenConns(envInt("DB_MAX_OPEN_CONNS", 60))
	db.SetMaxIdleConns(envInt("DB_MAX_IDLE_CONNS", 20))
	db.SetConnMaxLifetime(envDuration("DB_CONN_MAX_LIFETIME", 30*time.Minute))
	db.SetConnMaxIdleTime(envDuration("DB_CONN_MAX_IDLE_TIME", 5*time.Minute))

	return db
}

func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil || value < 1 {
		return fallback
	}
	return value
}

func envDuration(name string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(os.Getenv(name))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func GetDB() *sqlx.DB {
	return db
}
