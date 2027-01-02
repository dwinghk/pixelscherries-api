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
	"sync"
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
	if got := loginResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("login Cache-Control = %q, want no-store", got)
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
	if got := meResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("/me Cache-Control = %q, want no-store", got)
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
	if got := refreshResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("refresh Cache-Control = %q, want no-store", got)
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
	if got := logoutResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("logout Cache-Control = %q, want no-store", got)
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

func TestCrossSiteSimpleLoginIsRejected(t *testing.T) {
	server, _, _ := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}
	base := server.URL

	evilHeaders := jsonHeaders()
	evilHeaders["Origin"] = "https://evil.test"
	evilResp, evilBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), evilHeaders)
	if evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site login status = %d, want 403 (body %s)", evilResp.StatusCode, evilBody)
	}
	if len(evilResp.Cookies()) != 0 {
		t.Fatalf("cross-site login set cookies: %v", evilResp.Cookies())
	}
	if envelope := decodeErrorEnvelope(t, evilBody); envelope.Error.Code != "forbidden" {
		t.Errorf("cross-site login error code = %q, want forbidden", envelope.Error.Code)
	}

	allowedHeaders := jsonHeaders()
	allowedHeaders["Origin"] = "http://localhost:5173"
	allowedResp, allowedBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), allowedHeaders)
	if allowedResp.StatusCode != http.StatusOK {
		t.Fatalf("allowed-origin login status = %d, want 200 (body %s)", allowedResp.StatusCode, allowedBody)
	}
	if findCookie(allowedResp.Cookies(), identity.RefreshCookieName) == nil {
		t.Fatal("allowed-origin login did not set the refresh cookie")
	}
}

func TestLogoutFailureKeepsCookieAndReturnsServerError(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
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

	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE user_sessions RENAME TO user_sessions_unavailable`); err != nil {
		t.Fatalf("make session revocation fail: %v", err)
	}

	logoutResp, logoutBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/logout", nil, nil)
	if logoutResp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("logout status = %d, want 500 (body %s)", logoutResp.StatusCode, logoutBody)
	}
	if envelope := decodeErrorEnvelope(t, logoutBody); envelope.Error.Code != "internal_error" {
		t.Errorf("logout error code = %q, want internal_error", envelope.Error.Code)
	}
	if got := logoutResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("logout Cache-Control = %q, want no-store", got)
	}
	if got := logoutResp.Header.Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("failed logout changed cookies: %v", got)
	}

	if _, err := db.Pool.Exec(ctx, `ALTER TABLE user_sessions_unavailable RENAME TO user_sessions`); err != nil {
		t.Fatalf("restore session table: %v", err)
	}
	refreshResp, refreshBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/refresh", nil, nil)
	if refreshResp.StatusCode != http.StatusOK {
		t.Fatalf("refresh after failed logout = %d, want 200: cookie was cleared or session revoked (body %s)",
			refreshResp.StatusCode, refreshBody)
	}
}

func TestSuspendedBusinessBlocksShopSessions(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	base := server.URL
	ctx := context.Background()

	loginResp, loginPayload := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("setup login status = %d, want 200 (body %s)", loginResp.StatusCode, loginPayload)
	}
	login := decodeAuth(t, loginPayload)

	if _, err := db.Pool.Exec(ctx,
		`UPDATE businesses SET status = 'suspended' WHERE slug = 'serenity-massage'`,
	); err != nil {
		t.Fatalf("suspend business: %v", err)
	}

	anonymousClient := &http.Client{Timeout: 5 * time.Second}
	blockedResp, blockedBody := doRequest(t, anonymousClient, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("suspended-shop login status = %d, want 403 (body %s)", blockedResp.StatusCode, blockedBody)
	}
	if envelope := decodeErrorEnvelope(t, blockedBody); envelope.Error.Code != "business_unavailable" {
		t.Errorf("suspended-shop login code = %q, want business_unavailable", envelope.Error.Code)
	}

	refreshResp, refreshBody := doRequest(t, client, http.MethodPost, base+"/api/v1/auth/refresh", nil, nil)
	if refreshResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("suspended-shop refresh status = %d, want 401 (body %s)", refreshResp.StatusCode, refreshBody)
	}
	if envelope := decodeErrorEnvelope(t, refreshBody); envelope.Error.Code != "invalid_refresh_token" {
		t.Errorf("suspended-shop refresh code = %q, want invalid_refresh_token", envelope.Error.Code)
	}
	var revokedSessions int
	if err := db.Pool.QueryRow(ctx,
		`SELECT count(*) FROM user_sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE u.email = 'admin@serenity.hk'::citext AND s.revoked_at IS NOT NULL`,
	).Scan(&revokedSessions); err != nil {
		t.Fatalf("count revoked sessions: %v", err)
	}
	if revokedSessions == 0 {
		t.Error("suspension refresh rejection did not revoke the session")
	}

	meResp, meBody := doRequest(t, anonymousClient, http.MethodGet, base+"/api/v1/me", nil,
		map[string]string{"Authorization": "Bearer " + login.AccessToken})
	if meResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("suspended-shop /me status = %d, want 401 (body %s)", meResp.StatusCode, meBody)
	}

	superResp, superBody := doRequest(t, anonymousClient, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("super@platform.hk", "password"), jsonHeaders())
	if superResp.StatusCode != http.StatusOK {
		t.Fatalf("super-admin login while suspended status = %d, want 200 (body %s)", superResp.StatusCode, superBody)
	}

	if _, err := db.Pool.Exec(ctx,
		`UPDATE businesses SET status = 'active' WHERE slug = 'serenity-massage'`,
	); err != nil {
		t.Fatalf("reactivate business: %v", err)
	}
	reactivatedResp, reactivatedBody := doRequest(t, anonymousClient, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if reactivatedResp.StatusCode != http.StatusOK {
		t.Fatalf("reactivated-shop login status = %d, want 200 (body %s)", reactivatedResp.StatusCode, reactivatedBody)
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

func TestLoginRolePortal(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}
	base := server.URL
	roleBody := func(email, password, role string) []byte {
		payload := map[string]string{"email": email, "password": password}
		if role != "" {
			payload["role"] = role
		}
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal login: %v", err)
		}
		return body
	}
	login := func(email, password, role string) (*http.Response, []byte) {
		return doRequest(t, client, http.MethodPost, base+"/api/v1/auth/login",
			roleBody(email, password, role), jsonHeaders())
	}

	sessionsBefore := countRows(t, db.Pool, `SELECT count(*) FROM user_sessions`)
	for _, tc := range []struct {
		name       string
		email      string
		password   string
		role       string
		wantStatus int
		wantCode   string
	}{
		{name: "company admin on staff page", email: "admin@serenity.hk", password: "password", role: "staff", wantStatus: http.StatusForbidden, wantCode: "wrong_login_role"},
		{name: "company admin on super page", email: "admin@serenity.hk", password: "password", role: "super_admin", wantStatus: http.StatusForbidden, wantCode: "wrong_login_role"},
		{name: "staff on office page", email: "staff@serenity.hk", password: "password", role: "shop_admin", wantStatus: http.StatusForbidden, wantCode: "wrong_login_role"},
		{name: "super admin on office page", email: "super@platform.hk", password: "password", role: "shop_admin", wantStatus: http.StatusForbidden, wantCode: "wrong_login_role"},
		{name: "wrong password still generic", email: "admin@serenity.hk", password: "wrong", role: "shop_admin", wantStatus: http.StatusUnauthorized, wantCode: "invalid_credentials"},
		{name: "unknown role rejected", email: "admin@serenity.hk", password: "password", role: "owner", wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, body := login(tc.email, tc.password, tc.role)
			if response.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", response.StatusCode, tc.wantStatus, body)
			}
			if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", envelope.Error.Code, tc.wantCode)
			}
			if len(response.Cookies()) != 0 {
				t.Errorf("rejected login set %d cookies, want none", len(response.Cookies()))
			}
		})
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM user_sessions`); after != sessionsBefore {
		t.Errorf("rejected logins created %d sessions, want 0", after-sessionsBefore)
	}

	for _, tc := range []struct {
		name  string
		email string
		role  string
	}{
		{name: "super admin on HQ page", email: "super@platform.hk", role: "super_admin"},
		{name: "company admin on office page", email: "admin@serenity.hk", role: "shop_admin"},
		{name: "staff on crew page", email: "staff@serenity.hk", role: "staff"},
		{name: "login without a portal role", email: "admin@serenity.hk", role: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, body := login(tc.email, "password", tc.role)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", response.StatusCode, body)
			}
			if len(response.Cookies()) != 1 {
				t.Fatalf("login set %d cookies, want 1", len(response.Cookies()))
			}
		})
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

func findLogEntry(t *testing.T, buffer *bytes.Buffer, path string) map[string]any {
	t.Helper()
	var found map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		if entry["path"] == path {
			found = entry
		}
	}
	if found == nil {
		t.Fatalf("no log entry for path %q; log buffer: %s", path, buffer.String())
	}
	return found
}

func TestMeRequestLogIncludesUserID(t *testing.T) {
	server, _, logBuffer := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}

	_, loginBodyBytes := doRequest(t, client, http.MethodPost, server.URL+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	login := decodeAuth(t, loginBodyBytes)

	meResp, meBody := doRequest(t, client, http.MethodGet, server.URL+"/api/v1/me", nil,
		map[string]string{"Authorization": "Bearer " + login.AccessToken})
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("/me status = %d (body %s)", meResp.StatusCode, meBody)
	}

	entry := findLogEntry(t, logBuffer, "/api/v1/me")
	if entry["user_id"] != login.User.ID {
		t.Fatalf("/me log user_id = %v, want %s (entry: %v)", entry["user_id"], login.User.ID, entry)
	}
}

func TestUnknownRouteAndMethodUseErrorEnvelope(t *testing.T) {
	server, _, _ := newTestServer(t, nil)
	client := &http.Client{Timeout: 5 * time.Second}
	base := server.URL

	resp, body := doRequest(t, client, http.MethodGet, base+"/api/v1/nope", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown route status = %d, want 404 (body %s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("unknown route Content-Type = %q", ct)
	}
	envelope := decodeErrorEnvelope(t, body)
	if envelope.Error.Code != "not_found" {
		t.Errorf("unknown route code = %q, want not_found", envelope.Error.Code)
	}
	if envelope.Error.RequestID == "" || envelope.Error.RequestID != resp.Header.Get("X-Request-ID") {
		t.Errorf("unknown route request id mismatch: header %q body %q", resp.Header.Get("X-Request-ID"), envelope.Error.RequestID)
	}

	resp, body = doRequest(t, client, http.MethodGet, base+"/api/v1/auth/login", nil, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method status = %d, want 405 (body %s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("wrong method Content-Type = %q", ct)
	}
	envelope = decodeErrorEnvelope(t, body)
	if envelope.Error.Code != "method_not_allowed" {
		t.Errorf("wrong method code = %q, want method_not_allowed", envelope.Error.Code)
	}
	if envelope.Error.RequestID == "" || envelope.Error.RequestID != resp.Header.Get("X-Request-ID") {
		t.Errorf("wrong method request id mismatch: header %q body %q", resp.Header.Get("X-Request-ID"), envelope.Error.RequestID)
	}
}

func TestDisabledAndDeletedUserWithValidAccessToken(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	ctx := context.Background()

	staffJar, _ := cookiejar.New(nil)
	staffClient := &http.Client{Jar: staffJar, Timeout: 5 * time.Second}
	staffResp, staffBody := doRequest(t, staffClient, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("staff@serenity.hk", "password"), jsonHeaders())
	if staffResp.StatusCode != http.StatusOK {
		t.Fatalf("staff login status = %d (body %s)", staffResp.StatusCode, staffBody)
	}
	staffLogin := decodeAuth(t, staffBody)

	adminJar, _ := cookiejar.New(nil)
	adminClient := &http.Client{Jar: adminJar, Timeout: 5 * time.Second}
	adminResp, adminBody := doRequest(t, adminClient, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if adminResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login status = %d (body %s)", adminResp.StatusCode, adminBody)
	}
	adminLogin := decodeAuth(t, adminBody)

	if _, err := db.Pool.Exec(ctx, `UPDATE users SET status = 'disabled' WHERE email = 'staff@serenity.hk'`); err != nil {
		t.Fatalf("disable staff user: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM users WHERE email = 'admin@serenity.hk'`); err != nil {
		t.Fatalf("delete admin user: %v", err)
	}

	// A valid access token for a disabled user must not keep serving /me.
	resp, body := doRequest(t, staffClient, http.MethodGet, base+"/api/v1/me", nil,
		map[string]string{"Authorization": "Bearer " + staffLogin.AccessToken})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled user /me status = %d, want 401 (body %s)", resp.StatusCode, body)
	}
	if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != "unauthorized" {
		t.Errorf("disabled user /me code = %q, want unauthorized", envelope.Error.Code)
	}

	// Refresh must reject the disabled user and revoke the session.
	resp, body = doRequest(t, staffClient, http.MethodPost, base+"/api/v1/auth/refresh", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled user refresh status = %d, want 401 (body %s)", resp.StatusCode, body)
	}
	if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != "invalid_refresh_token" {
		t.Errorf("disabled user refresh code = %q, want invalid_refresh_token", envelope.Error.Code)
	}
	var active, total int
	if err := db.Pool.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE s.revoked_at IS NULL), count(*)
		 FROM user_sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'staff@serenity.hk'`,
	).Scan(&active, &total); err != nil {
		t.Fatalf("count staff sessions: %v", err)
	}
	if active != 0 || total != 1 {
		t.Errorf("disabled staff sessions active/total = %d/%d, want 0/1 (revoked, not deleted)", active, total)
	}

	// A deleted user must be rejected by /me and refresh with the old token/cookie.
	resp, body = doRequest(t, adminClient, http.MethodGet, base+"/api/v1/me", nil,
		map[string]string{"Authorization": "Bearer " + adminLogin.AccessToken})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("deleted user /me status = %d, want 401 (body %s)", resp.StatusCode, body)
	}
	if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != "unauthorized" {
		t.Errorf("deleted user /me code = %q, want unauthorized", envelope.Error.Code)
	}
	resp, body = doRequest(t, adminClient, http.MethodPost, base+"/api/v1/auth/refresh", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("deleted user refresh status = %d, want 401 (body %s)", resp.StatusCode, body)
	}
	if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != "invalid_refresh_token" {
		t.Errorf("deleted user refresh code = %q, want invalid_refresh_token", envelope.Error.Code)
	}
	var adminSessions int
	if err := db.Pool.QueryRow(ctx,
		`SELECT count(*) FROM user_sessions s WHERE s.user_id NOT IN (SELECT id FROM users)`,
	).Scan(&adminSessions); err != nil {
		t.Fatalf("count orphan sessions: %v", err)
	}
	if adminSessions != 0 {
		t.Errorf("orphan sessions after user delete = %d, want 0", adminSessions)
	}
}

func TestConcurrentRefreshHTTPOnlyOneSucceeds(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL

	noJar := &http.Client{Timeout: 5 * time.Second}
	loginResp, loginBodyBytes := doRequest(t, noJar, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("admin@serenity.hk", "password"), jsonHeaders())
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d (body %s)", loginResp.StatusCode, loginBodyBytes)
	}
	cookie := findCookie(loginResp.Cookies(), identity.RefreshCookieName)
	if cookie == nil || cookie.Value == "" {
		t.Fatal("login did not set a refresh cookie")
	}

	type result struct {
		status int
		err    error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			request, err := http.NewRequest(http.MethodPost, base+"/api/v1/auth/refresh", nil)
			if err != nil {
				results <- result{err: err}
				return
			}
			request.Header.Set("Cookie", identity.RefreshCookieName+"="+cookie.Value)
			response, err := noJar.Do(request)
			if err != nil {
				results <- result{err: err}
				return
			}
			defer response.Body.Close()
			_, _ = io.Copy(io.Discard, response.Body)
			results <- result{status: response.StatusCode}
		}()
	}
	wg.Wait()
	close(results)

	var successes, invalid int
	for item := range results {
		if item.err != nil {
			t.Fatalf("concurrent refresh request error: %v", item.err)
		}
		switch item.status {
		case http.StatusOK:
			successes++
		case http.StatusUnauthorized:
			invalid++
		default:
			t.Fatalf("unexpected refresh status %d", item.status)
		}
	}
	if successes != 1 || invalid != 1 {
		t.Fatalf("concurrent HTTP refresh successes/401s = %d/%d, want 1/1", successes, invalid)
	}

	var active, total int
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*) FILTER (WHERE s.revoked_at IS NULL), count(*)
		 FROM user_sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'admin@serenity.hk'`,
	).Scan(&active, &total); err != nil {
		t.Fatalf("count admin sessions: %v", err)
	}
	if active != 1 || total != 2 {
		t.Errorf("admin sessions active/total = %d/%d, want 1/2", active, total)
	}
}
