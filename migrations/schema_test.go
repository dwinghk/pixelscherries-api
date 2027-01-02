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
		"staff_services", "staff_working_hours", "audit_logs",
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

func TestBusinessLifecycleSchema(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()

	// Company contact fields: nullable for existing rows, E.164 when present.
	businessID := uuid.New()
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO businesses (id, name, slug, phone_e164, whatsapp_e164)
		 VALUES ($1::uuid, 'Contact Shop', 'contact-shop', '+85221234567', '+85291234567')`,
		businessID.String(),
	); err != nil {
		t.Fatalf("insert business with contacts: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO businesses (id, name, slug) VALUES ($1::uuid, 'No Contact', 'no-contact')`,
		uuid.NewString(),
	); err != nil {
		t.Fatalf("insert business with null contacts: %v", err)
	}
	for _, number := range []string{"85212345678", "+0123456789", "+852ABC1234"} {
		_, err := db.Pool.Exec(ctx,
			`INSERT INTO businesses (id, name, slug, phone_e164) VALUES ($1::uuid, $2, $3, $4)`,
			uuid.NewString(), "Bad Phone "+number, "bad-phone-"+uuid.NewString(), number,
		)
		requireState(t, err, "23514")
	}

	// A company delete removes all current tenant data and their sessions.
	userID := insertUser(t, db.Pool, "owner-lifecycle@example.com", "shop_admin", "active", &businessID)
	staffID := insertStaff(t, db.Pool, businessID, "Therapist")
	serviceID := insertService(t, db.Pool, businessID, "Massage", 60, 50000)
	clientID := uuid.New()
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO clients (id, business_id, phone_e164, name) VALUES ($1::uuid, $2::uuid, '+85290000001', 'Client')`,
		clientID.String(), businessID.String(),
	); err != nil {
		t.Fatalf("insert client: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`UPDATE staff SET user_id = $1::uuid WHERE id = $2::uuid`,
		userID.String(), staffID.String(),
	); err != nil {
		t.Fatalf("link staff login: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO staff_services (business_id, staff_id, service_id) VALUES ($1::uuid, $2::uuid, $3::uuid)`,
		businessID.String(), staffID.String(), serviceID.String(),
	); err != nil {
		t.Fatalf("insert staff service: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO staff_working_hours (id, business_id, staff_id, weekday, start_time, end_time)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 1, '09:00', '17:00')`,
		uuid.NewString(), businessID.String(), staffID.String(),
	); err != nil {
		t.Fatalf("insert working hours: %v", err)
	}
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO user_sessions (id, user_id, refresh_token_hash, expires_at)
		 VALUES ($1::uuid, $2::uuid, $3, now() + interval '1 day')`,
		uuid.NewString(), userID.String(), []byte("session-hash-"+uuid.NewString()),
	); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	auditID := uuid.NewString()
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO audit_logs (id, business_id, actor_user_id, action, entity_type, entity_id)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 'business.created', 'business', $2::uuid)`,
		auditID, businessID.String(), userID.String(),
	); err != nil {
		t.Fatalf("insert audit row: %v", err)
	}

	if _, err := db.Pool.Exec(ctx, `DELETE FROM businesses WHERE id = $1::uuid`, businessID.String()); err != nil {
		t.Fatalf("delete business: %v", err)
	}
	for _, table := range []string{"users", "staff", "services", "clients", "staff_services", "staff_working_hours"} {
		var count int
		if err := db.Pool.QueryRow(ctx,
			`SELECT count(*) FROM `+table+` WHERE business_id = $1::uuid`, businessID.String(),
		).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s rows after business delete = %d, want 0", table, count)
		}
	}
	var sessions int
	if err := db.Pool.QueryRow(ctx,
		`SELECT count(*) FROM user_sessions WHERE user_id = $1::uuid`, userID.String(),
	).Scan(&sessions); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 0 {
		t.Errorf("sessions after business delete = %d, want 0", sessions)
	}
	var auditBusinessID, auditActorID *uuid.UUID
	if err := db.Pool.QueryRow(ctx,
		`SELECT business_id, actor_user_id FROM audit_logs WHERE id = $1::uuid`, auditID,
	).Scan(&auditBusinessID, &auditActorID); err != nil {
		t.Fatalf("read retained audit row: %v", err)
	}
	if auditBusinessID != nil || auditActorID != nil {
		t.Errorf("retained audit FKs = %v/%v, want null/null", auditBusinessID, auditActorID)
	}

	// Removing a login keeps the staff profile with a null login link.
	linkedBusiness := insertBusiness(t, db.Pool, "staff-null-login")
	linkedUser := insertUser(t, db.Pool, "removed-login@example.com", "staff", "active", &linkedBusiness)
	linkedStaff := insertStaff(t, db.Pool, linkedBusiness, "Kept Therapist")
	if _, err := db.Pool.Exec(ctx,
		`UPDATE staff SET user_id = $1::uuid WHERE id = $2::uuid`,
		linkedUser.String(), linkedStaff.String(),
	); err != nil {
		t.Fatalf("link staff login: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, linkedUser.String()); err != nil {
		t.Fatalf("delete linked user: %v", err)
	}
	var remainingUser *uuid.UUID
	if err := db.Pool.QueryRow(ctx,
		`SELECT user_id FROM staff WHERE id = $1::uuid`, linkedStaff.String(),
	).Scan(&remainingUser); err != nil {
		t.Fatalf("read staff after user delete: %v", err)
	}
	if remainingUser != nil {
		t.Errorf("staff.user_id after user delete = %v, want nil", remainingUser)
	}
}

func TestAuditLogConstraints(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()
	businessID := insertBusiness(t, db.Pool, "audit-shop")
	userID := insertUser(t, db.Pool, "audit-actor@example.com", "super_admin", "active", nil)

	auditID := uuid.NewString()
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO audit_logs (id, business_id, actor_user_id, action, entity_type, entity_id, metadata, ip)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 'business.created', 'business', $2::uuid, '{"owner":"x"}'::jsonb, '127.0.0.1')`,
		auditID, businessID.String(), userID.String(),
	); err != nil {
		t.Fatalf("insert valid audit row: %v", err)
	}

	for _, statement := range []string{
		`INSERT INTO audit_logs (id, action, entity_type, metadata) VALUES ($1::uuid, 'x', 'business', '[]'::jsonb)`,
		`INSERT INTO audit_logs (id, action, entity_type) VALUES ($1::uuid, '', 'business')`,
		`INSERT INTO audit_logs (id, action, entity_type) VALUES ($1::uuid, 'x', '')`,
	} {
		_, err := db.Pool.Exec(ctx, statement, uuid.NewString())
		requireState(t, err, "23514")
	}

	if _, err := db.Pool.Exec(ctx, `DELETE FROM businesses WHERE id = $1::uuid`, businessID.String()); err != nil {
		t.Fatalf("delete audited business: %v", err)
	}
	var businessRef, actorRef *uuid.UUID
	if err := db.Pool.QueryRow(ctx,
		`SELECT business_id, actor_user_id FROM audit_logs WHERE id = $1::uuid`, auditID,
	).Scan(&businessRef, &actorRef); err != nil {
		t.Fatalf("read audit after business delete: %v", err)
	}
	if businessRef != nil {
		t.Errorf("audit.business_id = %v, want nil after business delete", businessRef)
	}
	if actorRef == nil {
		t.Errorf("audit.actor_user_id = nil, want super_admin actor retained")
	}
}

func TestBusinessForeignKeysCascade(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()
	rows, err := db.Pool.Query(ctx, `
		SELECT rel.relname, c.conname, c.confdeltype::text
		FROM pg_constraint c
		JOIN pg_class rel ON rel.oid = c.conrelid
		JOIN pg_class ref ON ref.oid = c.confrelid
		JOIN pg_namespace refns ON refns.oid = ref.relnamespace
		WHERE c.contype = 'f'
		  AND ref.relname = 'businesses'
		  AND refns.nspname = 'public'`)
	if err != nil {
		t.Fatalf("query business FKs: %v", err)
	}
	defer rows.Close()
	type businessFK struct {
		name   string
		action string
	}
	got := map[string][]businessFK{}
	for rows.Next() {
		var table, name, action string
		if err := rows.Scan(&table, &name, &action); err != nil {
			t.Fatalf("scan business FK: %v", err)
		}
		got[table] = append(got[table], businessFK{name: name, action: action})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate business FKs: %v", err)
	}
	want := map[string]string{
		"users":      "c",
		"staff":      "c",
		"services":   "c",
		"clients":    "c",
		"audit_logs": "n",
	}
	for table, action := range want {
		if len(got[table]) == 0 {
			t.Errorf("no FK from %s to businesses (all FKs: %v)", table, got)
			continue
		}
		for _, fk := range got[table] {
			if fk.action != action {
				t.Errorf("FK %s -> businesses delete action = %q, want %q (all FKs: %v)", fk.name, fk.action, action, got)
			}
		}
	}
	if len(got) != len(want) {
		t.Errorf("business FK table count = %d, want %d (got %v); every direct tenant FK must be explicitly classified", len(got), len(want), got)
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
