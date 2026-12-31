package authn

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"bookingsys/internal/platform/clock"
)

func newTestIssuer(fake *clock.Fake) *TokenIssuer {
	return NewTokenIssuer(strings.Repeat("k", 32), 15*time.Minute, fake)
}

func TestTokenIssueAndParse(t *testing.T) {
	fake := &clock.Fake{Current: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	issuer := newTestIssuer(fake)
	if issuer.TTL() != 15*time.Minute {
		t.Fatalf("TTL() = %v, want 15m", issuer.TTL())
	}

	userID := uuid.New()
	businessID := uuid.New()
	token, expiresAt, err := issuer.Issue(userID, RoleShopAdmin, &businessID)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	wantExpiry := time.Date(2026, 12, 31, 10, 15, 0, 0, time.UTC)
	if !expiresAt.Equal(wantExpiry) {
		t.Fatalf("expiresAt = %v, want %v", expiresAt, wantExpiry)
	}

	claims, err := issuer.Parse(token)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if claims.UserID != userID {
		t.Errorf("UserID = %v, want %v", claims.UserID, userID)
	}
	if claims.Role != RoleShopAdmin {
		t.Errorf("Role = %q, want %q", claims.Role, RoleShopAdmin)
	}
	if claims.BusinessID == nil || *claims.BusinessID != businessID {
		t.Errorf("BusinessID = %v, want %v", claims.BusinessID, businessID)
	}
	if claims.JTI == uuid.Nil {
		t.Error("JTI is nil")
	}
	if !claims.IssuedAt.Equal(time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("IssuedAt = %v", claims.IssuedAt)
	}
	if !claims.ExpiresAt.Equal(wantExpiry) {
		t.Errorf("ExpiresAt = %v, want %v", claims.ExpiresAt, wantExpiry)
	}
}

func TestTokenNilBusinessRoundTrips(t *testing.T) {
	fake := &clock.Fake{Current: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	issuer := newTestIssuer(fake)
	userID := uuid.New()

	token, _, err := issuer.Issue(userID, RoleSuperAdmin, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	claims, err := issuer.Parse(token)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if claims.BusinessID != nil {
		t.Fatalf("BusinessID = %v, want nil", claims.BusinessID)
	}
	if claims.Role != RoleSuperAdmin {
		t.Errorf("Role = %q, want %q", claims.Role, RoleSuperAdmin)
	}
}

func TestTokenExpires(t *testing.T) {
	fake := &clock.Fake{Current: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	issuer := newTestIssuer(fake)
	token, _, err := issuer.Issue(uuid.New(), RoleStaff, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	fake.Advance(15*time.Minute + time.Second)
	if _, err := issuer.Parse(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Parse after expiry: err = %v, want ErrInvalidToken", err)
	}
}

func rawClaims(fake *clock.Fake) jwt.MapClaims {
	now := fake.Now()
	return jwt.MapClaims{
		"iss":         "bookingsys-api",
		"sub":         uuid.New().String(),
		"exp":         now.Add(time.Hour).Unix(),
		"iat":         now.Unix(),
		"jti":         uuid.New().String(),
		"role":        "staff",
		"business_id": nil,
	}
}

func signMapClaims(t *testing.T, method jwt.SigningMethod, key any, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(method, claims)
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("signing test token with %s: %v", method.Alg(), err)
	}
	return signed
}

func TestTokenRejectsInvalid(t *testing.T) {
	fake := &clock.Fake{Current: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	key := strings.Repeat("k", 32)
	issuer := newTestIssuer(fake)

	otherIssuer := NewTokenIssuer(strings.Repeat("x", 32), 15*time.Minute, fake)
	otherToken, _, err := otherIssuer.Issue(uuid.New(), RoleStaff, nil)
	if err != nil {
		t.Fatalf("Issue with other key: %v", err)
	}

	hs512Claims := rawClaims(fake)
	hs512Token := signMapClaims(t, jwt.SigningMethodHS512, []byte(key), hs512Claims)

	noneClaims := rawClaims(fake)
	noneToken := signMapClaims(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, noneClaims)

	issuerClaims := rawClaims(fake)
	issuerClaims["iss"] = "someone-else"
	wrongIssuerToken := signMapClaims(t, jwt.SigningMethodHS256, []byte(key), issuerClaims)

	subjectClaims := rawClaims(fake)
	subjectClaims["sub"] = "not-a-uuid"
	badSubjectToken := signMapClaims(t, jwt.SigningMethodHS256, []byte(key), subjectClaims)

	missingExpClaims := rawClaims(fake)
	delete(missingExpClaims, "exp")
	missingExpToken := signMapClaims(t, jwt.SigningMethodHS256, []byte(key), missingExpClaims)

	cases := map[string]string{
		"token signed with another key": otherToken,
		"HS512 token":                   hs512Token,
		"alg none token":                noneToken,
		"wrong issuer":                  wrongIssuerToken,
		"non-UUID subject":              badSubjectToken,
		"missing expiry":                missingExpToken,
		"garbage":                       "not.a.jwt",
	}
	for name, token := range cases {
		if _, err := issuer.Parse(token); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestPrincipalContext(t *testing.T) {
	if _, ok := PrincipalFromContext(context.Background()); ok {
		t.Fatal("PrincipalFromContext found a principal in an empty context")
	}

	businessID := uuid.New()
	principal := Principal{UserID: uuid.New(), Role: RoleStaff, BusinessID: &businessID}
	ctx := WithPrincipal(context.Background(), principal)
	got, ok := PrincipalFromContext(ctx)
	if !ok {
		t.Fatal("PrincipalFromContext did not find the stored principal")
	}
	if got.UserID != principal.UserID || got.Role != principal.Role {
		t.Fatalf("principal = %+v, want %+v", got, principal)
	}
	if got.BusinessID == nil || *got.BusinessID != businessID {
		t.Fatalf("BusinessID = %v, want %v", got.BusinessID, businessID)
	}

	superCtx := WithPrincipal(context.Background(), Principal{UserID: uuid.New(), Role: RoleSuperAdmin})
	superGot, ok := PrincipalFromContext(superCtx)
	if !ok || superGot.BusinessID != nil {
		t.Fatalf("super admin principal = %+v, want nil BusinessID", superGot)
	}
}
