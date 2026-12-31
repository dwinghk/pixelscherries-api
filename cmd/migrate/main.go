package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"bookingsys/internal/config"
	"bookingsys/migrations"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	if len(os.Args) > 2 || (len(os.Args) == 2 && os.Args[1] != "up") {
		fmt.Fprintln(os.Stderr, "usage: migrate [up]")
		os.Exit(2)
	}

	dsn, err := config.LoadDatabase(os.LookupEnv)
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := migrations.Up(ctx, dsn); err != nil {
		logger.Error("migration failed", "error", err)
		os.Exit(1)
	}
	logger.Info("migrations applied")
}
