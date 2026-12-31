package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/config"
	"bookingsys/internal/devseed"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	appEnv := os.Getenv("APP_ENV")
	if appEnv == "" {
		appEnv = string(config.EnvDevelopment)
	}
	if appEnv != string(config.EnvDevelopment) {
		logger.Error("refusing to run dev seed: APP_ENV must be development", "app_env", appEnv)
		os.Exit(1)
	}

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
	if err := devseed.Seed(ctx, pool); err != nil {
		logger.Error("dev seed failed", "error", err)
		os.Exit(1)
	}
	logger.Info("dev seed applied", "business", devseed.BusinessName, "users", 3)
}
