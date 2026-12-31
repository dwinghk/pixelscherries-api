package middleware

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/httpserver"
)

type fakeParser struct {
	claims authn.AccessClaims
	err    error
}

func (f fakeParser) Parse(token string) (authn.AccessClaims, error) {
	if f.err != nil {
		return authn.AccessClaims{}, f.err
	}
	return f.claims, nil
}

func decodeErrorBody(t *testing.T, recorder *httptest.ResponseRecorder) httpserver.ErrorEnvelope {
	t.Helper()
	var envelope httpserver.ErrorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error body %q: %v", recorder.Body.String(), err)
	}
	return envelope
}

func TestRequireAuth(t *testing.T) {
	userID := uuid.New()
	businessID := uuid.New()
	claims := authn.AccessClaims{UserID: userID, Role: authn.RoleShopAdmin, BusinessID: &businessID}

	seen := authn.Principal{}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := authn.PrincipalFromContext(r.Context())
		if !ok {
			t.Error("handler did not see a principal")
		}
		seen = principal
		w.WriteHeader(http.StatusOK)
	})

	cases := []struct {
		name      string
		header    string
		parser    fakeParser
		wantCode  int
		wantError string
	}{
		{name: "missing header", header: "", parser: fakeParser{claims: claims}, wantCode: http.StatusUnauthorized, wantError: "unauthorized"},
		{name: "basic scheme", header: "Basic abc", parser: fakeParser{claims: claims}, wantCode: http.StatusUnauthorized, wantError: "unauthorized"},
		{name: "bearer without token", header: "Bearer", parser: fakeParser{claims: claims}, wantCode: http.StatusUnauthorized, wantError: "unauthorized"},
		{name: "bearer with only spaces", header: "Bearer    ", parser: fakeParser{claims: claims}, wantCode: http.StatusUnauthorized, wantError: "unauthorized"},
		{name: "extra fields", header: "Bearer a b", parser: fakeParser{claims: claims}, wantCode: http.StatusUnauthorized, wantError: "unauthorized"},
		{name: "parser rejects token", header: "Bearer bad", parser: fakeParser{err: authn.ErrInvalidToken}, wantCode: http.StatusUnauthorized, wantError: "unauthorized"},
		{name: "valid token", header: "Bearer good", parser: fakeParser{claims: claims}, wantCode: http.StatusOK},
		{name: "case-insensitive scheme", header: "bearer good", parser: fakeParser{claims: claims}, wantCode: http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seen = authn.Principal{}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
			if tc.header != "" {
				request.Header.Set("Authorization", tc.header)
			}
			RequireAuth(tc.parser)(next).ServeHTTP(recorder, request)

			if recorder.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body %s)", recorder.Code, tc.wantCode, recorder.Body.String())
			}
			if tc.wantError != "" {
				envelope := decodeErrorBody(t, recorder)
				if envelope.Error.Code != tc.wantError {
					t.Errorf("code = %q, want %q", envelope.Error.Code, tc.wantError)
				}
				if envelope.Error.Message != "Authentication required." {
					t.Errorf("message = %q", envelope.Error.Message)
				}
				return
			}
			if seen.UserID != userID || seen.Role != authn.RoleShopAdmin || seen.BusinessID == nil || *seen.BusinessID != businessID {
				t.Fatalf("handler principal = %+v, want %+v", seen, claims)
			}
		})
	}
}

func TestRequireRole(t *testing.T) {
	cases := []struct {
		name         string
		principal    *authn.Principal
		allowedRoles []authn.Role
		wantStatus   int
		wantCode     string
	}{
		{
			name:         "missing principal",
			principal:    nil,
			allowedRoles: []authn.Role{authn.RoleShopAdmin},
			wantStatus:   http.StatusUnauthorized,
			wantCode:     "unauthorized",
		},
		{
			name:         "allowed role",
			principal:    &authn.Principal{UserID: uuid.New(), Role: authn.RoleStaff},
			allowedRoles: []authn.Role{authn.RoleShopAdmin, authn.RoleStaff},
			wantStatus:   http.StatusOK,
		},
		{
			name:         "role not allowed",
			principal:    &authn.Principal{UserID: uuid.New(), Role: authn.RoleSuperAdmin},
			allowedRoles: []authn.Role{authn.RoleShopAdmin},
			wantStatus:   http.StatusForbidden,
			wantCode:     "forbidden",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			})
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/admin-only", nil)
			if tc.principal != nil {
				request = request.WithContext(authn.WithPrincipal(request.Context(), *tc.principal))
			}
			RequireRole(tc.allowedRoles...)(next).ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if tc.wantStatus == http.StatusOK {
				if !called {
					t.Fatal("next handler was not called")
				}
				return
			}
			if called {
				t.Fatal("next handler was called for a rejected request")
			}
			if envelope := decodeErrorBody(t, recorder); envelope.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", envelope.Error.Code, tc.wantCode)
			}
		})
	}
}

func TestRequireTenant(t *testing.T) {
	businessID := uuid.New()
	cases := []struct {
		name       string
		principal  *authn.Principal
		wantStatus int
		wantCode   string
	}{
		{
			name:       "missing principal",
			principal:  nil,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
		},
		{
			name:       "tenant principal",
			principal:  &authn.Principal{UserID: uuid.New(), Role: authn.RoleStaff, BusinessID: &businessID},
			wantStatus: http.StatusOK,
		},
		{
			name:       "principal without business",
			principal:  &authn.Principal{UserID: uuid.New(), Role: authn.RoleSuperAdmin},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			})
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/tenant-only", nil)
			if tc.principal != nil {
				request = request.WithContext(authn.WithPrincipal(request.Context(), *tc.principal))
			}
			RequireTenant(next).ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if tc.wantStatus == http.StatusOK {
				if !called {
					t.Fatal("next handler was not called")
				}
				return
			}
			if called {
				t.Fatal("next handler was called for a rejected request")
			}
			if envelope := decodeErrorBody(t, recorder); envelope.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", envelope.Error.Code, tc.wantCode)
			}
		})
	}
}

func TestRequireAuthDoesNotDiscloseParserErrors(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not run for an invalid token")
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	request.Header.Set("Authorization", "Bearer token")
	RequireAuth(fakeParser{err: errors.New("signature mismatch: secret detail")})(next).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
	if body := recorder.Body.String(); contains(body, "signature mismatch") || contains(body, "secret detail") {
		t.Fatalf("parser error leaked into response: %s", body)
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
