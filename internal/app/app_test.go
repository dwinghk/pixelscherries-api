package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookingsys/internal/app"
	"bookingsys/internal/config"
	"bookingsys/internal/devseed"
	"bookingsys/internal/modules/identity"
	"bookingsys/internal/platform/clock"
	"bookingsys/internal/platform/httpserver"
	"bookingsys/internal/testutil"
)

func newTestApp(t *testing.T, mutate func(*config.Config)) (*app.App, testutil.TestPostgres, *bytes.Buffer) {
	t.Helper()
	db := testutil.NewPostgres(t)
	ctx := context.Background()
	if err := devseed.Seed(ctx, db.Pool); err != nil {
		t.Fatalf("devseed.Seed: %v", err)
	}

	cfg := config.Config{
		AppEnv:                  config.EnvTest,
		DatabaseURL:             db.DSN,
		HTTPAddr:                ":0",
		JWTSigningKey:           "0123456789abcdef0123456789abcdef",
		JWTAccessTTL:            15 * time.Minute,
		RefreshTokenTTL:         720 * time.Hour,
		CookieSecure:            false,
		CookieDomain:            "",
		CORSAllowedOrigins:      []string{"http://localhost:5173"},
		LoginRateLimitPerMinute: 1000,
		LoginRateBurst:          1000,
		ShutdownTimeout:         5 * time.Second,
	}
	if mutate != nil {
		mutate(&cfg)
	}

	logBuffer := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logBuffer, nil))
	testClock := &clock.Fake{Current: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}

	a, err := app.New(ctx, cfg, app.WithClock(testClock), app.WithLogger(logger))
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(a.Close)
	return a, db, logBuffer
}

func newTestServer(t *testing.T, mutate func(*config.Config)) (*httptest.Server, testutil.TestPostgres, *bytes.Buffer) {
	t.Helper()
	a, db, logBuffer := newTestApp(t, mutate)
	server := httptest.NewServer(a.Handler())
	t.Cleanup(server.Close)
	return server, db, logBuffer
}

func doRequest(
	t *testing.T,
	client *http.Client,
	method, url string,
	body []byte,
	headers map[string]string,
) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return response, payload
}

func jsonHeaders() map[string]string {
	return map[string]string{"Content-Type": "application/json"}
}

func loginBody(email, password string) []byte {
	payload, _ := json.Marshal(map[string]string{"email": email, "password": password})
	return payload
}

func decodeAuth(t *testing.T, body []byte) identity.AuthResponse {
	t.Helper()
	var envelope struct {
		Data identity.AuthResponse `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode auth response %q: %v", string(body), err)
	}
	return envelope.Data
}

func decodeErrorEnvelope(t *testing.T, body []byte) httpserver.ErrorEnvelope {
	t.Helper()
	var envelope httpserver.ErrorEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode error response %q: %v", string(body), err)
	}
	return envelope
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestHealthAndReady(t *testing.T) {
	server, _, _ := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}

	for _, path := range []string{"/healthz", "/readyz"} {
		response, body := doRequest(t, client, http.MethodGet, server.URL+path, nil, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, want 200 (body %s)", path, response.StatusCode, body)
		}
		var payload map[string]string
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("%s body: %v", path, err)
		}
		if payload["status"] != "ok" {
			t.Errorf("%s status = %q, want ok", path, payload["status"])
		}
	}
}

func TestLoginMeRefreshLogoutFlow(t *testing.T) {
	server, _, _ := newTestServer(t, nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	base := server.URL

	loginResp, loginBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, want 200 (body %s)", loginResp.StatusCode, loginBody)
	}
	rawLogin := string(loginBody)
	if strings.Contains(rawLogin, "password_hash") {
		t.Fatal("login body contains password_hash")
	}
	if strings.Contains(rawLogin, `"refresh_token"`) {
		t.Fatal("login body contains refresh_token")
	}

	login := decodeAuth(t, loginBody)
	if login.AccessToken == "" || login.TokenType != "Bearer" || login.ExpiresIn != 900 {
		t.Fatalf("login data = %+v", login)
	}
	if login.User.Name != "May Wong" || login.User.Email != "admin@serenity.hk" ||
		login.User.Role != "shop_admin" || login.User.Status != "active" {
		t.Errorf("login user = %+v", login.User)
	}
	if login.User.BusinessID == nil || login.User.BusinessName == nil || *login.User.BusinessName != "Serenity Massage" {
		t.Errorf("login user business = %v/%v", login.User.BusinessID, login.User.BusinessName)
	}
	if login.User.StaffID != nil {
		t.Errorf("login user staff_id = %v, want nil", login.User.StaffID)
	}

	cookie := findCookie(loginResp.Cookies(), identity.RefreshCookieName)
	if cookie == nil || cookie.Value == "" {
		t.Fatal("login did not set a non-empty refresh_token cookie")
	}
	if cookie.Path != identity.RefreshCookiePath || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie attributes = path %q httpOnly %v sameSite %v", cookie.Path, cookie.HttpOnly, cookie.SameSite)
	}
	if cookie.Secure {
		t.Error("cookie Secure is true with COOKIE_SECURE=false")
	}
	if !strings.Contains(loginResp.Header.Get("Set-Cookie"), "SameSite=Lax") {
		t.Errorf("Set-Cookie header = %q", loginResp.Header.Get("Set-Cookie"))
	}
	oldRefresh := cookie.Value

	meResp, meBody := doRequest(t, client, http.MethodGet, base+"/api/v1/me", nil,
		map[string]string{"Authorization": "Bearer " + login.AccessToken})
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("/me status = %d, want 200 (body %s)", meResp.StatusCode, meBody)
	}
	var me struct {
		Data struct {
			User identity.UserResponse `json:"user"`
		} `json:"data"`
	}
	if err := json.Unmarshal(meBody, &me); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if !reflect.DeepEqual(me.Data.User, login.User) {
		t.Errorf("/me user = %+v, want %+v", me.Data.User, login.User)
	}

	refreshResp, refreshBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/refresh", nil, nil)
	if refreshResp.StatusCode != http.StatusOK {
		t.Fatalf("refresh status = %d, want 200 (body %s)", refreshResp.StatusCode, refreshBody)
	}
	rotated := decodeAuth(t, refreshBody)
	if rotated.AccessToken == "" || rotated.AccessToken == login.AccessToken {
		t.Fatal("refresh did not issue a new access token")
	}
	rotatedCookie := findCookie(refreshResp.Cookies(), identity.RefreshCookieName)
	if rotatedCookie == nil || rotatedCookie.Value == "" || rotatedCookie.Value == oldRefresh {
		t.Fatal("refresh did not rotate the cookie")
	}

	replayClient := &http.Client{Timeout: 5 * time.Second}
	replayResp, replayBody := doRequest(t, replayClient, http.MethodPost, base+"/api/v1/auth/refresh", nil,
		map[string]string{"Cookie": identity.RefreshCookieName + "=" + oldRefresh})
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old refresh token status = %d, want 401 (body %s)", replayResp.StatusCode, replayBody)
	}
	if envelope := decodeErrorEnvelope(t, replayBody); envelope.Error.Code != "invalid_refresh_token" {
		t.Errorf("old refresh token error code = %q", envelope.Error.Code)
	}

	logoutResp, logoutBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/logout", nil, nil)
	if logoutResp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204 (body %s)", logoutResp.StatusCode, logoutBody)
	}
	setCookie := logoutResp.Header.Get("Set-Cookie")
	if !strings.Contains(setCookie, identity.RefreshCookieName+"=") || !strings.Contains(setCookie, "Max-Age=0") {
		t.Errorf("logout Set-Cookie = %q, want cleared refresh cookie", setCookie)
	}

	afterLogoutResp, afterLogoutBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/refresh", nil, nil)
	if afterLogoutResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("refresh after logout status = %d, want 401 (body %s)", afterLogoutResp.StatusCode, afterLogoutBody)
	}
	if envelope := decodeErrorEnvelope(t, afterLogoutBody); envelope.Error.Code != "invalid_refresh_token" {
		t.Errorf("refresh after logout error code = %q", envelope.Error.Code)
	}

	anonResp, anonBody := doRequest(t, replayClient, http.MethodGet, base+"/api/v1/me", nil, nil)
	if anonResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous /me status = %d, want 401", anonResp.StatusCode)
	}
	envelope := decodeErrorEnvelope(t, anonBody)
	if envelope.Error.Code != "unauthorized" || envelope.Error.RequestID == "" {
		t.Errorf("anonymous error envelope = %+v", envelope.Error)
	}
	headerID := anonResp.Header.Get("X-Request-ID")
	if headerID == "" || headerID != envelope.Error.RequestID {
		t.Errorf("request id mismatch: header %q body %q", headerID, envelope.Error.RequestID)
	}
}

func TestLoginRolesAndSecrets(t *testing.T) {
	server, _, logBuffer := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}
	base := server.URL

	loginAs := func(email string) identity.AuthResponse {
		t.Helper()
		response, body := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
			loginBody(email, "password"), jsonHeaders())
		if response.StatusCode != http.StatusOK {
			t.Fatalf("login %s status = %d (body %s)", email, response.StatusCode, body)
		}
		raw := string(body)
		if strings.Contains(raw, "password_hash") || strings.Contains(raw, `"refresh_token"`) {
			t.Fatalf("login %s body leaks secrets: %s", email, raw)
		}
		return decodeAuth(t, body)
	}

	staff := loginAs("staff@serenity.hk")
	if staff.User.Role != "staff" || staff.User.StaffID == nil || *staff.User.StaffID == "" {
		t.Errorf("staff login user = %+v", staff.User)
	}
	super := loginAs("super@platform.hk")
	if super.User.Role != "super_admin" || super.User.BusinessID != nil || super.User.BusinessName != nil {
		t.Errorf("super admin login user = %+v", super.User)
	}

	logged := logBuffer.String()
	for _, secret := range []string{
		"password",
		staff.AccessToken,
		super.AccessToken,
	} {
		if secret != "" && strings.Contains(logged, secret) {
			t.Fatalf("log buffer contains a secret value (%d chars)", len(secret))
		}
	}
}

func TestLoginFailuresAndDisabledUser(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}
	base := server.URL

	failures := []struct {
		name       string
		body       []byte
		wantStatus int
		wantCode   string
	}{
		{name: "wrong password", body: loginBody("admin@serenity.hk", "wrong"), wantStatus: http.StatusUnauthorized, wantCode: "invalid_credentials"},
		{name: "unknown email", body: loginBody("nobody@example.com", "password"), wantStatus: http.StatusUnauthorized, wantCode: "invalid_credentials"},
		{name: "malformed json", body: []byte(`{"email":"admin@serenity.hk"`), wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "unknown field", body: []byte(`{"email":"admin@serenity.hk","password":"password","extra":true}`), wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "empty fields", body: []byte(`{"email":"","password":""}`), wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "bad email", body: loginBody("not-an-email", "password"), wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "password too long", body: loginBody("admin@serenity.hk", strings.Repeat("a", 1025)), wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			response, body := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login", tc.body, jsonHeaders())
			if response.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", response.StatusCode, tc.wantStatus, body)
			}
			if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", envelope.Error.Code, tc.wantCode)
			}
		})
	}

	if _, err := db.Pool.Exec(context.Background(),
		`UPDATE users SET status = 'disabled' WHERE email = 'admin@serenity.hk'`); err != nil {
		t.Fatalf("disable admin: %v", err)
	}
	disabledResp, disabledBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if disabledResp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled user status = %d, want 403 (body %s)", disabledResp.StatusCode, disabledBody)
	}
	if envelope := decodeErrorEnvelope(t, disabledBody); envelope.Error.Code != "account_disabled" {
		t.Errorf("disabled user error code = %q", envelope.Error.Code)
	}

	oversized := []byte(`{"email":"admin@serenity.hk","password":"` + strings.Repeat("a", 1<<20+100) + `"}`)
	oversizedResp, oversizedBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login", oversized, jsonHeaders())
	if oversizedResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want 413 (body %.200s)", oversizedResp.StatusCode, oversizedBody)
	}
	if envelope := decodeErrorEnvelope(t, oversizedBody); envelope.Error.Code != "payload_too_large" {
		t.Errorf("oversized body error code = %q", envelope.Error.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	server, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.LoginRateLimitPerMinute = 1
		cfg.LoginRateBurst = 1
	})
	client := &http.Client{Timeout: 5 * time.Second}
	base := server.URL

	first, firstBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first login status = %d, want 200 (body %s)", first.StatusCode, firstBody)
	}

	headers := jsonHeaders()
	headers["X-Forwarded-For"] = "10.9.8.7"
	second, secondBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "wrong"), headers)
	if second.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second login status = %d, want 429 (body %s)", second.StatusCode, secondBody)
	}
	retryAfter, err := strconv.Atoi(second.Header.Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Errorf("Retry-After = %q, want an integer >= 1", second.Header.Get("Retry-After"))
	}
	if envelope := decodeErrorEnvelope(t, secondBody); envelope.Error.Code != "rate_limited" {
		t.Errorf("rate limit error code = %q", envelope.Error.Code)
	}
}

func TestCORSAndRequestID(t *testing.T) {
	server, _, _ := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}
	base := server.URL

	preflightHeaders := map[string]string{
		"Origin":                        "http://localhost:5173",
		"Access-Control-Request-Method": "POST",
	}
	preflightResp, _ := doRequest(t, client, http.MethodOptions, base+"/api/v1/auth/login", nil, preflightHeaders)
	if preflightResp.StatusCode != http.StatusNoContent {
		t.Fatalf("allowed preflight status = %d, want 204", preflightResp.StatusCode)
	}
	if got := preflightResp.Header.Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("allowed preflight ACAO = %q", got)
	}
	if got := preflightResp.Header.Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("allowed preflight credentials = %q", got)
	}

	evilHeaders := map[string]string{
		"Origin":                        "https://evil.test",
		"Access-Control-Request-Method": "POST",
	}
	evilResp, evilBody := doRequest(t, client, http.MethodOptions, base+"/api/v1/auth/login", nil, evilHeaders)
	if evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed preflight status = %d, want 403 (body %s)", evilResp.StatusCode, evilBody)
	}
	if evilResp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("disallowed preflight received ACAO")
	}
	if envelope := decodeErrorEnvelope(t, evilBody); envelope.Error.Code != "forbidden" {
		t.Errorf("disallowed preflight code = %q", envelope.Error.Code)
	}

	echoResp, _ := doRequest(t, client, http.MethodGet, base+"/healthz", nil,
		map[string]string{"X-Request-ID": "smoke-123"})
	if got := echoResp.Header.Get("X-Request-ID"); got != "smoke-123" {
		t.Errorf("echoed request id = %q, want smoke-123", got)
	}

	badResp, _ := doRequest(t, client, http.MethodGet, base+"/healthz", nil,
		map[string]string{"X-Request-ID": "bad id with spaces"})
	replacement := badResp.Header.Get("X-Request-ID")
	if replacement == "bad id with spaces" {
		t.Fatal("invalid request id was echoed unchanged")
	}
	if _, err := uuid.Parse(replacement); err != nil {
		t.Errorf("replacement request id %q is not a UUID: %v", replacement, err)
	}
}
