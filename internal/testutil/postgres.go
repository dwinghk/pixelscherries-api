package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/migrations"
)

type TestPostgres struct {
	Pool *pgxpool.Pool
	DSN  string
}

// NewPostgres creates a uniquely named temporary database on the server named by
// TEST_DATABASE_URL, applies the embedded migrations, opens a pool, and drops the
// database when the test finishes. The test is skipped when TEST_DATABASE_URL is unset.
func NewPostgres(t *testing.T) TestPostgres {
	t.Helper()

	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping Postgres integration test")
	}

	parsed, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("testutil: parse TEST_DATABASE_URL: %v", err)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		t.Fatalf("testutil: TEST_DATABASE_URL must be a postgres:// URL")
	}

	ctx := context.Background()
	admin, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("testutil: open admin connection: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Fatalf("testutil: ping Postgres: %v", err)
	}

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		admin.Close()
		t.Fatalf("testutil: random database suffix: %v", err)
	}
	dbName := fmt.Sprintf("bookingsys_test_%d_%s", time.Now().UnixNano(), hex.EncodeToString(suffix))
	quoted := pgx.Identifier{dbName}.Sanitize()

	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
		admin.Close()
		t.Fatalf("testutil: create test database: %v", err)
	}
	admin.Close()

	testURL := *parsed
	testURL.Path = "/" + dbName
	dsn := testURL.String()

	var pool *pgxpool.Pool
	t.Cleanup(func() {
		if pool != nil {
			pool.Close()
		}
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		dropAdmin, err := pgxpool.New(dropCtx, adminURL)
		if err != nil {
			t.Logf("testutil: open connection to drop %s: %v", dbName, err)
			return
		}
		defer dropAdmin.Close()
		if _, err := dropAdmin.Exec(dropCtx, "DROP DATABASE IF EXISTS "+quoted+" WITH (FORCE)"); err != nil {
			t.Logf("testutil: drop test database %s: %v", dbName, err)
		}
	})

	if err := migrations.Up(ctx, dsn); err != nil {
		t.Fatalf("testutil: apply migrations: %v", err)
	}

	pool, err = pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("testutil: open test pool: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("testutil: ping test database: %v", err)
	}

	return TestPostgres{Pool: pool, DSN: dsn}
}
