package main

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/bootstrap"
	"bookingsys/internal/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	dsn, err := config.LoadDatabase(os.LookupEnv)
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		logger.Error("open database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		logger.Error("ping database", "error", err)
		os.Exit(1)
	}

	input := bootstrap.AdminInput{
		Email:    os.Getenv("BOOTSTRAP_ADMIN_EMAIL"),
		Password: os.Getenv("BOOTSTRAP_ADMIN_PASSWORD"),
		Name:     os.Getenv("BOOTSTRAP_ADMIN_NAME"),
	}
	created, err := bootstrap.Admin(ctx, pool, input)
	if err != nil {
		logger.Error("super admin bootstrap failed", "error", err)
		os.Exit(1)
	}
	if created {
		logger.Info("super admin created", "email", strings.ToLower(strings.TrimSpace(input.Email)))
	} else {
		logger.Info("super admin already exists; bootstrap skipped")
	}
}
