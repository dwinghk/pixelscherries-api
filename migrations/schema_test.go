package migrations_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/testutil"
	"bookingsys/migrations"
)

func requireState(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected SQLSTATE %s, got nil error", want)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("expected pg error %s, got %v", want, err)
	}
	if pgErr.Code != want {
		t.Fatalf("SQLSTATE = %s (%s), want %s", pgErr.Code, pgErr.Message, want)
	}
}

func insertBusiness(t *testing.T, pool *pgxpool.Pool, slug string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO businesses (id, name, slug) VALUES ($1::uuid, $2, $3)`,
		id.String(), "Business "+slug, slug,
	); err != nil {
		t.Fatalf("insert business: %v", err)
	}
	return id
}

func insertUser(t *testing.T, pool *pgxpool.Pool, email, role, status string, businessID *uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var businessArg any
	if businessID != nil {
		businessArg = businessID.String()
	}
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, $4, $5, $6, $7)`,
		id.String(), businessArg, email, "hash", "Test User", role, status,
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	return id
}

func insertStaff(t *testing.T, pool *pgxpool.Pool, businessID uuid.UUID, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO staff (id, business_id, display_name) VALUES ($1::uuid, $2::uuid, $3)`,
		id.String(), businessID.String(), name,
	); err != nil {
		t.Fatalf("insert staff: %v", err)
	}
	return id
}

func insertService(t *testing.T, pool *pgxpool.Pool, businessID uuid.UUID, name string, duration int, price int64) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO services (id, business_id, name, duration_minutes, price_minor)
		 VALUES ($1::uuid, $2::uuid, $3, $4, $5)`,
		id.String(), businessID.String(), name, duration, price,
	); err != nil {
		t.Fatalf("insert service: %v", err)
	}
	return id
}

func TestMigrationsApplyAndRerun(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()

	if err := migrations.Up(ctx, db.DSN); err != nil {
		t.Fatalf("re-running migrations: %v", err)
	}

	rows, err := db.Pool.Query(ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate tables: %v", err)
	}
	rows.Close()
	for _, name := range []string{
		"businesses", "users", "user_sessions", "staff", "services", "clients",
		"staff_services", "staff_working_hours",
	} {
		if !tables[name] {
			t.Errorf("table %s is missing (found %v)", name, tables)
		}
	}

	extRows, err := db.Pool.Query(ctx, `SELECT extname FROM pg_extension`)
	if err != nil {
		t.Fatalf("query extensions: %v", err)
	}
	extensions := map[string]bool{}
	for extRows.Next() {
		var name string
		if err := extRows.Scan(&name); err != nil {
			t.Fatalf("scan extension: %v", err)
		}
		extensions[name] = true
	}
	if err := extRows.Err(); err != nil {
		t.Fatalf("iterate extensions: %v", err)
	}
	extRows.Close()
	for _, name := range []string{"citext", "btree_gist"} {
		if !extensions[name] {
			t.Errorf("extension %s is missing (found %v)", name, extensions)
		}
	}
}

func TestUserConstraints(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()
	businessID := insertBusiness(t, db.Pool, "user-check")

	insertUser(t, db.Pool, "owner@example.com", "shop_admin", "active", &businessID)

	_, err := db.Pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, 'hash', 'Duplicate', 'shop_admin', 'active')`,
		uuid.NewString(), businessID.String(), "OWNER@EXAMPLE.COM")
	requireState(t, err, "23505")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, 'hash', 'Platform', 'super_admin', 'active')`,
		uuid.NewString(), businessID.String(), "platform-with-business@example.com")
	requireState(t, err, "23514")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, NULL, $2::citext, 'hash', 'Orphan', 'shop_admin', 'active')`,
		uuid.NewString(), "orphan@example.com")
	requireState(t, err, "23514")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, 'hash', 'Bad Role', 'manager', 'active')`,
		uuid.NewString(), businessID.String(), "bad-role@example.com")
	requireState(t, err, "23514")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, 'hash', 'Bad Status', 'shop_admin', 'deleted')`,
		uuid.NewString(), businessID.String(), "bad-status@example.com")
	requireState(t, err, "23514")
}

func TestCatalogConstraints(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()
	businessA := insertBusiness(t, db.Pool, "catalog-a")
	businessB := insertBusiness(t, db.Pool, "catalog-b")

	staffA := insertStaff(t, db.Pool, businessA, "Staff A")
	staffB := insertStaff(t, db.Pool, businessB, "Staff B")
	serviceA := insertService(t, db.Pool, businessA, "Service A", 60, 58000)
	serviceB := insertService(t, db.Pool, businessB, "Service B", 90, 88000)

	// Composite FKs must reject a row that mixes tenants.
	_, err := db.Pool.Exec(ctx,
		`INSERT INTO staff_services (business_id, staff_id, service_id)
		 VALUES ($1::uuid, $2::uuid, $3::uuid)`,
		businessA.String(), staffA.String(), serviceB.String())
	requireState(t, err, "23503")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO staff_services (business_id, staff_id, service_id)
		 VALUES ($1::uuid, $2::uuid, $3::uuid)`,
		businessA.String(), staffB.String(), serviceA.String())
	requireState(t, err, "23503")

	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO staff_services (business_id, staff_id, service_id)
		 VALUES ($1::uuid, $2::uuid, $3::uuid)`,
		businessA.String(), staffA.String(), serviceA.String()); err != nil {
		t.Fatalf("valid staff_services row: %v", err)
	}

	// Working-hours CHECKs and the composite staff FK.
	_, err = db.Pool.Exec(ctx,
		`INSERT INTO staff_working_hours (id, business_id, staff_id, weekday, start_time, end_time)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 7, '09:00', '17:00')`,
		uuid.NewString(), businessA.String(), staffA.String())
	requireState(t, err, "23514")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO staff_working_hours (id, business_id, staff_id, weekday, start_time, end_time)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 1, '17:00', '17:00')`,
		uuid.NewString(), businessA.String(), staffA.String())
	requireState(t, err, "23514")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO staff_working_hours (id, business_id, staff_id, weekday, start_time, end_time)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 1, '18:00', '09:00')`,
		uuid.NewString(), businessA.String(), staffA.String())
	requireState(t, err, "23514")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO staff_working_hours (id, business_id, staff_id, weekday, start_time, end_time)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 1, '09:00', '17:00')`,
		uuid.NewString(), businessA.String(), staffB.String())
	requireState(t, err, "23503")

	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO staff_working_hours (id, business_id, staff_id, weekday, start_time, end_time)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 1, '09:00', '17:00')`,
		uuid.NewString(), businessA.String(), staffA.String()); err != nil {
		t.Fatalf("valid working-hours row: %v", err)
	}

	// Service value checks.
	_, err = db.Pool.Exec(ctx,
		`INSERT INTO services (id, business_id, name, duration_minutes, price_minor)
		 VALUES ($1::uuid, $2::uuid, 'Zero duration', 0, 100)`,
		uuid.NewString(), businessA.String())
	requireState(t, err, "23514")

	_, err = db.Pool.Exec(ctx,
		`INSERT INTO services (id, business_id, name, duration_minutes, price_minor)
		 VALUES ($1::uuid, $2::uuid, 'Negative price', 60, -1)`,
		uuid.NewString(), businessA.String())
	requireState(t, err, "23514")

	// Partial unique phone per business, and cross-business reuse.
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO clients (id, business_id, phone_e164, name) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		uuid.NewString(), businessA.String(), "+85290000000", "Client A1"); err != nil {
		t.Fatalf("insert client: %v", err)
	}
	_, err = db.Pool.Exec(ctx,
		`INSERT INTO clients (id, business_id, phone_e164, name) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		uuid.NewString(), businessA.String(), "+85290000000", "Client A2")
	requireState(t, err, "23505")

	if _, err := db.Pool.Exec(ctx,
		`UPDATE clients SET deleted_at = now() WHERE business_id = $1::uuid AND phone_e164 = $2`,
		businessA.String(), "+85290000000"); err != nil {
		t.Fatalf("soft-delete client: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO clients (id, business_id, phone_e164, name) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		uuid.NewString(), businessA.String(), "+85290000000", "Client A3"); err != nil {
		t.Fatalf("reuse soft-deleted phone: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO clients (id, business_id, phone_e164, name) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		uuid.NewString(), businessB.String(), "+85290000000", "Client B1"); err != nil {
		t.Fatalf("same phone in another business: %v", err)
	}

	// Session token hashes are unique.
	userID := insertUser(t, db.Pool, "sessions@example.com", "staff", "active", &businessA)
	expires := time.Now().Add(time.Hour)
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO user_sessions (id, user_id, refresh_token_hash, expires_at) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		uuid.NewString(), userID.String(), []byte("same-hash"), expires); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	_, err = db.Pool.Exec(ctx,
		`INSERT INTO user_sessions (id, user_id, refresh_token_hash, expires_at) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		uuid.NewString(), userID.String(), []byte("same-hash"), expires)
	requireState(t, err, "23505")
}
