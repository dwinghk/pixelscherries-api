package identity

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"bookingsys/internal/platform/authn"
)

func TestFindUser(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	admin, err := f.repo.FindUserByEmail(ctx, "ADMIN@SERENITY.HK")
	if err != nil {
		t.Fatalf("FindUserByEmail(admin, mixed case): %v", err)
	}
	if admin.ID != f.adminID || admin.Role != authn.RoleShopAdmin || admin.Status != UserStatusActive {
		t.Errorf("admin = %+v", admin)
	}
	if admin.Email != "admin@serenity.hk" || admin.Name != "May Wong" {
		t.Errorf("admin email/name = %q/%q", admin.Email, admin.Name)
	}
	if admin.BusinessName == nil || *admin.BusinessName != "Serenity Massage" {
		t.Errorf("admin BusinessName = %v", admin.BusinessName)
	}
	if admin.StaffID != nil {
		t.Errorf("admin StaffID = %v, want nil", admin.StaffID)
	}
	if admin.PasswordHash != f.passwordHash {
		t.Errorf("admin PasswordHash not loaded from the users row")
	}

	mei, err := f.repo.FindUserByEmail(ctx, "STAFF@SERENITY.HK")
	if err != nil {
		t.Fatalf("FindUserByEmail(mei): %v", err)
	}
	if mei.StaffID == nil || *mei.StaffID != f.meiStaffID {
		t.Errorf("mei StaffID = %v, want %v", mei.StaffID, f.meiStaffID)
	}

	former, err := f.repo.FindUserByEmail(ctx, "former@serenity.hk")
	if err != nil {
		t.Fatalf("FindUserByEmail(former): %v", err)
	}
	if former.StaffID != nil {
		t.Errorf("soft-deleted staff still linked: %v", former.StaffID)
	}

	super, err := f.repo.FindUserByEmail(ctx, "super@platform.hk")
	if err != nil {
		t.Fatalf("FindUserByEmail(super): %v", err)
	}
	if super.BusinessID != nil || super.BusinessName != nil {
		t.Errorf("super admin business = %v/%v, want nil/nil", super.BusinessID, super.BusinessName)
	}

	byID, err := f.repo.FindUserByID(ctx, f.meiUserID)
	if err != nil {
		t.Fatalf("FindUserByID(mei): %v", err)
	}
	if byID.ID != f.meiUserID || byID.Email != "staff@serenity.hk" || byID.StaffID == nil {
		t.Errorf("FindUserByID(mei) = %+v", byID)
	}

	if _, err := f.repo.FindUserByEmail(ctx, "nobody@example.com"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown email: err = %v, want ErrUserNotFound", err)
	}
	if _, err := f.repo.FindUserByID(ctx, uuid.New()); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown id: err = %v, want ErrUserNotFound", err)
	}
}
