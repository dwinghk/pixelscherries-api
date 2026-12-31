package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/clock"
	"bookingsys/internal/testutil"
)

type fixture struct {
	pool   *pgxpool.Pool
	repo   *Repository
	svc    *Service
	issuer *authn.TokenIssuer
	clk    *clock.Fake
	now    time.Time

	businessID uuid.UUID
	adminID    uuid.UUID
	meiUserID  uuid.UUID
	meiStaffID uuid.UUID
	disabledID uuid.UUID
	invitedID  uuid.UUID
	superID    uuid.UUID
	formerID   uuid.UUID

	passwordHash string
}

type sessionRecord struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	ExpiresAt time.Time
	RevokedAt *time.Time
	UserAgent string
	IP        string
	CreatedAt time.Time
}

func insertTestBusiness(t *testing.T, pool *pgxpool.Pool, name, slug string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO businesses (id, name, slug) VALUES ($1::uuid, $2, $3)`,
		id.String(), name, slug,
	); err != nil {
		t.Fatalf("insert business: %v", err)
	}
	return id
}

func insertTestUser(
	t *testing.T,
	pool *pgxpool.Pool,
	email, name, role, status, passwordHash string,
	businessID *uuid.UUID,
) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var businessArg any
	if businessID != nil {
		businessArg = businessID.String()
	}
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, $4, $5, $6, $7)`,
		id.String(), businessArg, email, passwordHash, name, role, status,
	); err != nil {
		t.Fatalf("insert user %s: %v", email, err)
	}
	return id
}

func insertTestStaff(
	t *testing.T,
	pool *pgxpool.Pool,
	businessID, userID uuid.UUID,
	name string,
	deleted bool,
) uuid.UUID {
	t.Helper()
	id := uuid.New()
	deletedAt := any(nil)
	if deleted {
		deletedAt = time.Now()
	}
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO staff (id, business_id, user_id, display_name, deleted_at)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5)`,
		id.String(), businessID.String(), userID.String(), name, deletedAt,
	); err != nil {
		t.Fatalf("insert staff %s: %v", name, err)
	}
	return id
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := testutil.NewPostgres(t)

	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Current: now}

	hasher := authn.NewPasswordHasher()
	passwordHash, err := hasher.Hash("password")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	businessID := insertTestBusiness(t, db.Pool, "Serenity Massage", "serenity-massage")

	f := &fixture{
		pool:         db.Pool,
		clk:          clk,
		now:          now,
		businessID:   businessID,
		passwordHash: passwordHash,
	}

	f.adminID = insertTestUser(t, db.Pool, "admin@serenity.hk", "May Wong", "shop_admin", UserStatusActive, passwordHash, &businessID)
	f.meiUserID = insertTestUser(t, db.Pool, "staff@serenity.hk", "Mei Chan", "staff", UserStatusActive, passwordHash, &businessID)
	f.meiStaffID = insertTestStaff(t, db.Pool, businessID, f.meiUserID, "Mei Chan", false)
	f.disabledID = insertTestUser(t, db.Pool, "disabled@serenity.hk", "Disabled User", "shop_admin", UserStatusDisabled, passwordHash, &businessID)
	f.invitedID = insertTestUser(t, db.Pool, "invited@serenity.hk", "Invited User", "staff", UserStatusInvited, passwordHash, &businessID)
	f.superID = insertTestUser(t, db.Pool, "super@platform.hk", "Kelvin Ho", "super_admin", UserStatusActive, passwordHash, nil)
	f.formerID = insertTestUser(t, db.Pool, "former@serenity.hk", "Former Staff", "staff", UserStatusActive, passwordHash, &businessID)
	insertTestStaff(t, db.Pool, businessID, f.formerID, "Former Staff", true)

	f.repo = NewRepository(db.Pool)
	f.issuer = authn.NewTokenIssuer(
		"0123456789abcdef0123456789abcdef",
		15*time.Minute,
		clk,
	)
	f.svc, err = NewService(f.repo, hasher, f.issuer, clk, 720*time.Hour)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return f
}

func (f *fixture) sessionCount(t *testing.T, userID uuid.UUID, activeOnly bool) int {
	t.Helper()
	query := `SELECT count(*) FROM user_sessions WHERE user_id = $1::uuid`
	if activeOnly {
		query += ` AND revoked_at IS NULL`
	}
	var count int
	if err := f.pool.QueryRow(context.Background(), query, userID.String()).Scan(&count); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return count
}

func (f *fixture) sessionByHash(t *testing.T, hash []byte) sessionRecord {
	t.Helper()
	var record sessionRecord
	err := f.pool.QueryRow(context.Background(),
		`SELECT id, user_id, expires_at, revoked_at, user_agent, COALESCE(host(ip), ''), created_at
		 FROM user_sessions WHERE refresh_token_hash = $1`,
		hash,
	).Scan(&record.ID, &record.UserID, &record.ExpiresAt, &record.RevokedAt, &record.UserAgent, &record.IP, &record.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("session not found by hash")
		}
		t.Fatalf("query session: %v", err)
	}
	return record
}

func (f *fixture) lastLogin(t *testing.T, userID uuid.UUID) *time.Time {
	t.Helper()
	var lastLogin *time.Time
	if err := f.pool.QueryRow(context.Background(),
		`SELECT last_login_at FROM users WHERE id = $1::uuid`, userID.String(),
	).Scan(&lastLogin); err != nil {
		t.Fatalf("query last_login_at: %v", err)
	}
	return lastLogin
}
