package bootstrap

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookingsys/internal/modules/identity"
	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/clock"
	"bookingsys/internal/testutil"
)

const strongPassword = "correct horse battery"

type adminRow struct {
	id           uuid.UUID
	email        string
	name         string
	role         string
	status       string
	businessID   *uuid.UUID
	passwordHash string
}

func superAdminRows(t *testing.T, database testutil.TestPostgres) []adminRow {
	t.Helper()
	rows, err := database.Pool.Query(context.Background(),
		`SELECT id, email, name, role, status, business_id, password_hash
		 FROM users WHERE role = 'super_admin' ORDER BY email`)
	if err != nil {
		t.Fatalf("query super admins: %v", err)
	}
	defer rows.Close()
	var result []adminRow
	for rows.Next() {
		var row adminRow
		if err := rows.Scan(&row.id, &row.email, &row.name, &row.role, &row.status, &row.businessID, &row.passwordHash); err != nil {
			t.Fatalf("scan super admin: %v", err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate super admins: %v", err)
	}
	return result
}

func TestAdminCreatesSuperAdminOnceAndCanLogin(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()

	created, err := Admin(ctx, db.Pool, AdminInput{
		Email:    "  Root@Example.COM ",
		Password: strongPassword,
		Name:     "  Root Admin  ",
	})
	if err != nil {
		t.Fatalf("Admin: %v", err)
	}
	if !created {
		t.Fatal("created = false, want true for a fresh database")
	}

	admins := superAdminRows(t, db)
	if len(admins) != 1 {
		t.Fatalf("super admins = %d, want 1", len(admins))
	}
	admin := admins[0]
	if admin.email != "root@example.com" {
		t.Errorf("email = %q, want normalized lowercase", admin.email)
	}
	if admin.name != "Root Admin" {
		t.Errorf("name = %q, want trimmed", admin.name)
	}
	if admin.role != "super_admin" || admin.status != "active" || admin.businessID != nil {
		t.Errorf("admin = %+v, want active super_admin with nil business_id", admin)
	}
	if !authn.NewPasswordHasher().Verify(strongPassword, admin.passwordHash) {
		t.Error("stored password hash does not verify the bootstrap password")
	}

	// A second call must be a no-op and must not create another super admin or rewrite the password.
	created, err = Admin(ctx, db.Pool, AdminInput{
		Email:    "second@example.com",
		Password: "another strong password",
		Name:     "Second",
	})
	if err != nil {
		t.Fatalf("Admin (second): %v", err)
	}
	if created {
		t.Fatal("second Admin call created another super admin")
	}
	if again := superAdminRows(t, db); len(again) != 1 || again[0].id != admin.id || again[0].passwordHash != admin.passwordHash {
		t.Fatalf("super admin rows changed on second call: %+v", again)
	}

	// The bootstrapped admin must be able to sign in with the normal identity service.
	fake := &clock.Fake{Current: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)}
	hasher := authn.NewPasswordHasher()
	issuer := authn.NewTokenIssuer("0123456789abcdef0123456789abcdef", 15*time.Minute, fake)
	service, err := identity.NewService(identity.NewRepository(db.Pool), hasher, issuer, fake, 720*time.Hour)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	result, err := service.Login(ctx, "root@example.com", strongPassword, "", "")
	if err != nil {
		t.Fatalf("Login with bootstrapped admin: %v", err)
	}
	if result.User.Role != authn.RoleSuperAdmin || result.User.BusinessID != nil || result.User.BusinessName != nil {
		t.Errorf("login user = %+v, want super_admin without business", result.User)
	}
}

func TestAdminDefaultsNameAndValidatesInput(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()

	invalid := []struct {
		name  string
		input AdminInput
	}{
		{name: "missing email", input: AdminInput{Password: strongPassword}},
		{name: "invalid email", input: AdminInput{Email: "not-an-email", Password: strongPassword}},
		{name: "missing password", input: AdminInput{Email: "root@example.com"}},
		{name: "short password", input: AdminInput{Email: "root@example.com", Password: "short"}},
		{name: "password longer than login limit", input: AdminInput{Email: "root@example.com", Password: strings.Repeat("a", 1025)}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			created, err := Admin(ctx, db.Pool, tc.input)
			if err == nil {
				t.Fatal("Admin returned nil error for invalid input")
			}
			if created {
				t.Fatal("Admin reported created=true for invalid input")
			}
			if rows := superAdminRows(t, db); len(rows) != 0 {
				t.Fatalf("invalid input inserted super admins: %+v", rows)
			}
		})
	}

	created, err := Admin(ctx, db.Pool, AdminInput{Email: "root@example.com", Password: strongPassword})
	if err != nil {
		t.Fatalf("Admin with blank name: %v", err)
	}
	if !created {
		t.Fatal("Admin with blank name did not create the user")
	}
	if admins := superAdminRows(t, db); len(admins) != 1 || admins[0].name != "Super Admin" {
		t.Fatalf("blank name was not defaulted to Super Admin: %+v", admins)
	}
}

func TestAdminSkipsWhenAnotherSuperAdminAlreadyExists(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()

	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, NULL, $2::citext, $3, 'Existing Root', 'super_admin', 'active')`,
		uuid.NewString(), "existing@example.com", "not-a-real-hash",
	); err != nil {
		t.Fatalf("insert existing super admin: %v", err)
	}

	created, err := Admin(ctx, db.Pool, AdminInput{Email: "new@example.com", Password: strongPassword, Name: "New"})
	if err != nil {
		t.Fatalf("Admin: %v", err)
	}
	if created {
		t.Fatal("Admin created a second super admin")
	}
	admins := superAdminRows(t, db)
	if len(admins) != 1 || admins[0].email != "existing@example.com" {
		t.Fatalf("super admins = %+v, want only the pre-existing one", admins)
	}
}

func TestAdminRejectsNilPool(t *testing.T) {
	if _, err := Admin(context.Background(), nil, AdminInput{Email: "root@example.com", Password: strongPassword}); err == nil {
		t.Fatal("Admin(nil pool) returned nil error")
	}
}
