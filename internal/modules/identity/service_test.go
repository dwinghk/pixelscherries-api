package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookingsys/internal/platform/authn"
)

func TestLoginSuccess(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	if _, err := f.svc.Login(ctx, "admin@serenity.hk", "wrong", "ua", "203.0.113.5"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: err = %v, want ErrInvalidCredentials", err)
	}
	if n := f.sessionCount(t, f.adminID, false); n != 0 {
		t.Fatalf("wrong password created %d sessions", n)
	}
	if f.lastLogin(t, f.adminID) != nil {
		t.Fatal("wrong password updated last_login_at")
	}

	if _, err := f.svc.Login(ctx, "nobody@example.com", "password", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown email: err = %v, want ErrInvalidCredentials", err)
	}
	if _, err := f.svc.Login(ctx, "   ", "password", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("blank email: err = %v, want ErrInvalidCredentials", err)
	}
	if _, err := f.svc.Login(ctx, "disabled@serenity.hk", "password", "", ""); !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("disabled user: err = %v, want ErrAccountDisabled", err)
	}
	if n := f.sessionCount(t, f.disabledID, false); n != 0 {
		t.Fatalf("disabled user login created %d sessions", n)
	}
	if _, err := f.svc.Login(ctx, "invited@serenity.hk", "password", "", ""); !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("invited user: err = %v, want ErrAccountDisabled", err)
	}
	if n := f.sessionCount(t, f.invitedID, false); n != 0 {
		t.Fatalf("invited user login created %d sessions", n)
	}

	result, err := f.svc.Login(ctx, " Admin@Serenity.HK ", "password", "test-agent", "203.0.113.10")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if result.ExpiresIn != 900 {
		t.Errorf("ExpiresIn = %d, want 900", result.ExpiresIn)
	}
	if result.User.ID != f.adminID || result.User.Role != authn.RoleShopAdmin {
		t.Errorf("user = %+v", result.User)
	}
	if result.User.BusinessName == nil || *result.User.BusinessName != "Serenity Massage" {
		t.Errorf("BusinessName = %v", result.User.BusinessName)
	}
	if !result.RefreshExpiresAt.Equal(f.now.Add(720 * time.Hour)) {
		t.Errorf("RefreshExpiresAt = %v, want %v", result.RefreshExpiresAt, f.now.Add(720*time.Hour))
	}

	claims, err := f.issuer.Parse(result.AccessToken)
	if err != nil {
		t.Fatalf("Parse(access token): %v", err)
	}
	if claims.UserID != f.adminID || claims.Role != authn.RoleShopAdmin {
		t.Errorf("claims = %+v", claims)
	}
	if claims.BusinessID == nil || *claims.BusinessID != f.businessID {
		t.Errorf("claims.BusinessID = %v, want %v", claims.BusinessID, f.businessID)
	}

	if n := f.sessionCount(t, f.adminID, false); n != 1 {
		t.Fatalf("session count = %d, want 1", n)
	}
	hash := sha256.Sum256([]byte(result.RefreshToken))
	record := f.sessionByHash(t, hash[:])
	if record.UserID != f.adminID {
		t.Errorf("session user = %v, want %v", record.UserID, f.adminID)
	}
	if !record.ExpiresAt.Equal(result.RefreshExpiresAt) {
		t.Errorf("session expires_at = %v, want %v", record.ExpiresAt, result.RefreshExpiresAt)
	}
	if record.RevokedAt != nil {
		t.Errorf("new session is revoked at %v", record.RevokedAt)
	}
	if record.UserAgent != "test-agent" || record.IP != "203.0.113.10" {
		t.Errorf("session agent/ip = %q/%q", record.UserAgent, record.IP)
	}
	if last := f.lastLogin(t, f.adminID); last == nil || !last.Equal(f.now) {
		t.Errorf("last_login_at = %v, want %v", last, f.now)
	}

	mei, err := f.svc.Login(ctx, "staff@serenity.hk", "password", "amei", "")
	if err != nil {
		t.Fatalf("Login(mei): %v", err)
	}
	if mei.User.StaffID == nil || *mei.User.StaffID != f.meiStaffID {
		t.Errorf("mei StaffID = %v, want %v", mei.User.StaffID, f.meiStaffID)
	}
	meiSession := f.sessionByHash(t, sha256Sum(mei.RefreshToken))
	if meiSession.IP != "" {
		t.Errorf("empty ip stored as %q, want empty", meiSession.IP)
	}

	super, err := f.svc.Login(ctx, "super@platform.hk", "password", "", "")
	if err != nil {
		t.Fatalf("Login(super): %v", err)
	}
	if super.User.BusinessID != nil || super.User.BusinessName != nil {
		t.Errorf("super admin business = %v/%v, want nil/nil", super.User.BusinessID, super.User.BusinessName)
	}
}

func TestRefreshRotatesAndRejectsReplay(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	login, err := f.svc.Login(ctx, "admin@serenity.hk", "password", "original-agent", "203.0.113.1")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	oldHash := sha256Sum(login.RefreshToken)
	f.clk.Advance(5 * time.Minute)

	rotated, err := f.svc.Refresh(ctx, login.RefreshToken, "rotated-agent", "203.0.113.2")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rotated.RefreshToken == login.RefreshToken {
		t.Fatal("refresh token was not rotated")
	}
	if rotated.AccessToken == login.AccessToken {
		t.Fatal("access token was not reissued")
	}
	if rotated.ExpiresIn != 900 || rotated.User.ID != f.adminID {
		t.Errorf("rotated result = %+v", rotated)
	}
	claims, err := f.issuer.Parse(rotated.AccessToken)
	if err != nil {
		t.Fatalf("Parse(rotated access): %v", err)
	}
	if claims.UserID != f.adminID || claims.BusinessID == nil || *claims.BusinessID != f.businessID {
		t.Errorf("rotated claims = %+v", claims)
	}

	oldRecord := f.sessionByHash(t, oldHash)
	if oldRecord.RevokedAt == nil || !oldRecord.RevokedAt.Equal(f.clk.Now()) {
		t.Errorf("old session revoked_at = %v, want %v", oldRecord.RevokedAt, f.clk.Now())
	}
	newHash := sha256Sum(rotated.RefreshToken)
	newRecord := f.sessionByHash(t, newHash)
	if newRecord.RevokedAt != nil || newRecord.UserID != f.adminID {
		t.Errorf("new session = %+v", newRecord)
	}
	if !newRecord.ExpiresAt.Equal(f.clk.Now().Add(720 * time.Hour)) {
		t.Errorf("new session expires_at = %v", newRecord.ExpiresAt)
	}
	if newRecord.UserAgent != "rotated-agent" || newRecord.IP != "203.0.113.2" {
		t.Errorf("new session agent/ip = %q/%q", newRecord.UserAgent, newRecord.IP)
	}

	if _, err := f.svc.Refresh(ctx, login.RefreshToken, "", ""); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Fatalf("replay old token: err = %v, want ErrInvalidRefreshToken", err)
	}

	third, err := f.svc.Refresh(ctx, rotated.RefreshToken, "", "")
	if err != nil {
		t.Fatalf("Refresh with rotated token: %v", err)
	}
	if third.RefreshToken == rotated.RefreshToken {
		t.Fatal("second refresh did not rotate the token")
	}
	if total, active := f.sessionCount(t, f.adminID, false), f.sessionCount(t, f.adminID, true); total != 3 || active != 1 {
		t.Errorf("sessions total/active = %d/%d, want 3/1", total, active)
	}
}

func TestRefreshRejectsExpiredAndDisabledUsers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	login, err := f.svc.Login(ctx, "admin@serenity.hk", "password", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	f.clk.Advance(720*time.Hour + time.Second)
	if _, err := f.svc.Refresh(ctx, login.RefreshToken, "", ""); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Fatalf("expired refresh: err = %v, want ErrInvalidRefreshToken", err)
	}

	meiLogin, err := f.svc.Login(ctx, "staff@serenity.hk", "password", "agent", "203.0.113.9")
	if err != nil {
		t.Fatalf("Login(mei): %v", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET status = 'disabled' WHERE id = $1::uuid`, f.meiUserID.String()); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if _, err := f.svc.Refresh(ctx, meiLogin.RefreshToken, "", ""); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Fatalf("disabled user refresh: err = %v, want ErrInvalidRefreshToken", err)
	}
	record := f.sessionByHash(t, sha256Sum(meiLogin.RefreshToken))
	if record.RevokedAt == nil {
		t.Fatal("disabled user's session was not revoked on refused refresh")
	}
}

func TestRefreshRejectsUnknownTokens(t *testing.T) {
	f := newFixture(t)
	for _, raw := range []string{"", "not-a-real-token"} {
		if _, err := f.svc.Refresh(context.Background(), raw, "", ""); !errors.Is(err, ErrInvalidRefreshToken) {
			t.Errorf("Refresh(%q): err = %v, want ErrInvalidRefreshToken", raw, err)
		}
	}
}

func TestConcurrentRefreshOnlyOneSucceeds(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	login, err := f.svc.Login(ctx, "admin@serenity.hk", "password", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.svc.Refresh(ctx, login.RefreshToken, "", "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	var successes, invalid int
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrInvalidRefreshToken):
			invalid++
		default:
			t.Fatalf("unexpected refresh error: %v", err)
		}
	}
	if successes != 1 || invalid != 1 {
		t.Fatalf("successes/invalid = %d/%d, want 1/1", successes, invalid)
	}
	if total, active := f.sessionCount(t, f.adminID, false), f.sessionCount(t, f.adminID, true); total != 2 || active != 1 {
		t.Fatalf("sessions total/active = %d/%d, want 2/1", total, active)
	}
}

func TestLogoutRevokesIdempotently(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	login, err := f.svc.Login(ctx, "admin@serenity.hk", "password", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := f.svc.Logout(ctx, login.RefreshToken); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if n := f.sessionCount(t, f.adminID, true); n != 0 {
		t.Fatalf("active sessions after logout = %d, want 0", n)
	}
	if _, err := f.svc.Refresh(ctx, login.RefreshToken, "", ""); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Fatalf("Refresh after logout: err = %v, want ErrInvalidRefreshToken", err)
	}

	for _, raw := range []string{login.RefreshToken, "", "unknown-token"} {
		if err := f.svc.Logout(ctx, raw); err != nil {
			t.Errorf("Logout(%q) = %v, want nil", raw, err)
		}
	}
}

func TestMe(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	user, err := f.svc.Me(ctx, f.adminID)
	if err != nil {
		t.Fatalf("Me(admin): %v", err)
	}
	if user.ID != f.adminID || user.Email != "admin@serenity.hk" || user.Role != authn.RoleShopAdmin {
		t.Errorf("Me(admin) = %+v", user)
	}
	if _, err := f.svc.Me(ctx, f.disabledID); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("Me(disabled): err = %v, want ErrUserNotFound", err)
	}
	if _, err := f.svc.Me(ctx, uuid.New()); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("Me(unknown): err = %v, want ErrUserNotFound", err)
	}
}

func sha256Sum(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return bytes.Clone(sum[:])
}
