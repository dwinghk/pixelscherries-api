package devseed

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookingsys/internal/modules/identity"
	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/clock"
	"bookingsys/internal/testutil"
)

type seededUser struct {
	id           uuid.UUID
	name         string
	role         string
	status       string
	businessID   *uuid.UUID
	passwordHash string
}

func TestSeedIsIdempotentAndLoginsWork(t *testing.T) {
	db := testutil.NewPostgres(t)
	ctx := context.Background()

	if err := Seed(ctx, db.Pool); err != nil {
		t.Fatalf("Seed (first): %v", err)
	}

	var businessID uuid.UUID
	var businessName string
	if err := db.Pool.QueryRow(ctx,
		`SELECT id, name FROM businesses WHERE slug = $1`, BusinessSlug,
	).Scan(&businessID, &businessName); err != nil {
		t.Fatalf("select seeded business: %v", err)
	}
	if businessName != BusinessName {
		t.Errorf("business name = %q, want %q", businessName, BusinessName)
	}

	readUsers := func() map[string]seededUser {
		t.Helper()
		rows, err := db.Pool.Query(ctx,
			`SELECT id, email, name, role, status, business_id, password_hash FROM users ORDER BY email`)
		if err != nil {
			t.Fatalf("select users: %v", err)
		}
		defer rows.Close()
		users := map[string]seededUser{}
		for rows.Next() {
			var id uuid.UUID
			var email string
			var user seededUser
			if err := rows.Scan(&id, &email, &user.name, &user.role, &user.status, &user.businessID, &user.passwordHash); err != nil {
				t.Fatalf("scan user: %v", err)
			}
			user.id = id
			users[email] = user
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate users: %v", err)
		}
		return users
	}

	users := readUsers()
	if len(users) != 3 {
		t.Fatalf("seeded users = %d, want 3", len(users))
	}
	expectations := map[string]struct {
		name string
		role string
	}{
		"admin@serenity.hk": {name: "May Wong", role: "shop_admin"},
		"staff@serenity.hk": {name: "Mei Chan", role: "staff"},
		"super@platform.hk": {name: "Kelvin Ho", role: "super_admin"},
	}
	hasher := authn.NewPasswordHasher()
	for email, want := range expectations {
		user, ok := users[email]
		if !ok {
			t.Errorf("user %s is missing", email)
			continue
		}
		if user.name != want.name || user.role != want.role || user.status != "active" {
			t.Errorf("user %s = %s/%s/%s, want %s/%s/active", email, user.name, user.role, user.status, want.name, want.role)
		}
		if !hasher.Verify("password", user.passwordHash) {
			t.Errorf("user %s password hash does not verify the dev password", email)
		}
		if email == "super@platform.hk" {
			if user.businessID != nil {
				t.Errorf("super admin business_id = %v, want nil", user.businessID)
			}
		} else if user.businessID == nil || *user.businessID != businessID {
			t.Errorf("user %s business_id = %v, want %v", email, user.businessID, businessID)
		}
	}

	var staffCount int
	var staffID uuid.UUID
	var staffBusinessID uuid.UUID
	var staffDisplayName string
	var staffBookable bool
	if err := db.Pool.QueryRow(ctx,
		`SELECT count(*) FROM staff WHERE user_id = (SELECT id FROM users WHERE email = 'staff@serenity.hk')`,
	).Scan(&staffCount); err != nil {
		t.Fatalf("count staff: %v", err)
	}
	if staffCount != 1 {
		t.Fatalf("staff rows for Mei = %d, want 1", staffCount)
	}
	if err := db.Pool.QueryRow(ctx,
		`SELECT id, business_id, display_name, is_bookable FROM staff
		 WHERE user_id = (SELECT id FROM users WHERE email = 'staff@serenity.hk')`,
	).Scan(&staffID, &staffBusinessID, &staffDisplayName, &staffBookable); err != nil {
		t.Fatalf("select Mei staff: %v", err)
	}
	if staffDisplayName != "Mei Chan" || staffBusinessID != businessID || !staffBookable {
		t.Errorf("Mei staff = %q/%v/%v", staffDisplayName, staffBusinessID, staffBookable)
	}

	if err := Seed(ctx, db.Pool); err != nil {
		t.Fatalf("Seed (second): %v", err)
	}
	again := readUsers()
	if len(again) != 3 {
		t.Fatalf("users after second Seed = %d, want 3", len(again))
	}
	for email, before := range users {
		after := again[email]
		if after.id != before.id || after.passwordHash != before.passwordHash {
			t.Errorf("second Seed rewrote user %s", email)
		}
	}
	var businessCount int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM businesses WHERE slug = $1`, BusinessSlug).Scan(&businessCount); err != nil {
		t.Fatalf("count businesses: %v", err)
	}
	if businessCount != 1 {
		t.Fatalf("businesses with slug %q = %d, want 1", BusinessSlug, businessCount)
	}
	if err := db.Pool.QueryRow(ctx,
		`SELECT count(*) FROM staff WHERE user_id = (SELECT id FROM users WHERE email = 'staff@serenity.hk')`,
	).Scan(&staffCount); err != nil {
		t.Fatalf("count staff after second Seed: %v", err)
	}
	if staffCount != 1 {
		t.Fatalf("staff rows after second Seed = %d, want 1", staffCount)
	}

	fake := &clock.Fake{Current: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	repo := identity.NewRepository(db.Pool)
	issuer := authn.NewTokenIssuer("0123456789abcdef0123456789abcdef", 15*time.Minute, fake)
	svc, err := identity.NewService(repo, hasher, issuer, fake, 720*time.Hour)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	admin, err := svc.Login(ctx, "admin@serenity.hk", "password", "", "")
	if err != nil {
		t.Fatalf("admin login: %v", err)
	}
	if admin.User.Role != authn.RoleShopAdmin || admin.User.BusinessName == nil || *admin.User.BusinessName != "Serenity Massage" {
		t.Errorf("admin login user = %+v", admin.User)
	}
	if admin.User.StaffID != nil {
		t.Errorf("admin StaffID = %v, want nil", admin.User.StaffID)
	}

	staff, err := svc.Login(ctx, "staff@serenity.hk", "password", "", "")
	if err != nil {
		t.Fatalf("staff login: %v", err)
	}
	if staff.User.Role != authn.RoleStaff || staff.User.StaffID == nil || *staff.User.StaffID != staffID {
		t.Errorf("staff login user = %+v, want StaffID %v", staff.User, staffID)
	}

	super, err := svc.Login(ctx, "super@platform.hk", "password", "", "")
	if err != nil {
		t.Fatalf("super admin login: %v", err)
	}
	if super.User.Role != authn.RoleSuperAdmin || super.User.BusinessID != nil || super.User.BusinessName != nil {
		t.Errorf("super admin login user = %+v", super.User)
	}
}
