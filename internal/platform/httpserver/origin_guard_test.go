package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGuardUnsafeOrigins(t *testing.T) {
	const allowedOrigin = "https://app.example.test"

	tests := []struct {
		name         string
		method       string
		origin       string
		secFetchSite string
		wantStatus   int
		wantCode     string
		wantCalled   bool
	}{
		{
			name:       "allowed origin post",
			method:     http.MethodPost,
			origin:     allowedOrigin,
			wantStatus: http.StatusNoContent,
			wantCalled: true,
		},
		{
			name:       "disallowed origin post",
			method:     http.MethodPost,
			origin:     "https://evil.test",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "null origin post",
			method:     http.MethodPost,
			origin:     "null",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:         "allowed cross-site origin is still allowed",
			method:       http.MethodPost,
			origin:       allowedOrigin,
			secFetchSite: "cross-site",
			wantStatus:   http.StatusNoContent,
			wantCalled:   true,
		},
		{
			name:       "missing origin and fetch metadata is allowed",
			method:     http.MethodPost,
			wantStatus: http.StatusNoContent,
			wantCalled: true,
		},
		{
			name:         "cross-site without origin is rejected",
			method:       http.MethodPost,
			secFetchSite: "cross-site",
			wantStatus:   http.StatusForbidden,
			wantCode:     "forbidden",
		},
		{
			name:         "cross-site fetch metadata is case insensitive",
			method:       http.MethodPatch,
			secFetchSite: "Cross-Site",
			wantStatus:   http.StatusForbidden,
			wantCode:     "forbidden",
		},
		{
			name:       "get with an evil origin is unaffected",
			method:     http.MethodGet,
			origin:     "https://evil.test",
			wantStatus: http.StatusNoContent,
			wantCalled: true,
		},
		{
			name:       "head is safe",
			method:     http.MethodHead,
			origin:     "https://evil.test",
			wantStatus: http.StatusNoContent,
			wantCalled: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusNoContent)
			})
			request := httptest.NewRequest(test.method, "/api/v1/auth/login", nil)
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			if test.secFetchSite != "" {
				request.Header.Set("Sec-Fetch-Site", test.secFetchSite)
			}
			recorder := httptest.NewRecorder()

			GuardUnsafeOrigins([]string{allowedOrigin})(next).ServeHTTP(recorder, request)

			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", recorder.Code, test.wantStatus, recorder.Body.String())
			}
			if called != test.wantCalled {
				t.Fatalf("next handler called = %v, want %v", called, test.wantCalled)
			}
			if test.wantCode != "" {
				envelope := decodeError(t, recorder)
				if envelope.Error.Code != test.wantCode {
					t.Errorf("error code = %q, want %q", envelope.Error.Code, test.wantCode)
				}
			}
		})
	}
}
