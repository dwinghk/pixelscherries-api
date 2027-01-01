package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func lookupFrom(env map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	}
}

func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":    "postgres://user:pass@localhost:5432/bookingsys?sslmode=disable",
		"JWT_SIGNING_KEY": strings.Repeat("k", 32),
	}
}

func TestLoadAPIDefaults(t *testing.T) {
	cfg, err := LoadAPI(lookupFrom(validEnv()))
	if err != nil {
		t.Fatalf("LoadAPI returned error: %v", err)
	}
	if cfg.AppEnv != EnvDevelopment {
		t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, EnvDevelopment)
	}
	if cfg.DatabaseURL != validEnv()["DATABASE_URL"] {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.JWTSigningKey != validEnv()["JWT_SIGNING_KEY"] {
		t.Errorf("JWTSigningKey not loaded")
	}
	if cfg.JWTAccessTTL != 15*time.Minute {
		t.Errorf("JWTAccessTTL = %v, want 15m", cfg.JWTAccessTTL)
	}
	if cfg.RefreshTokenTTL != 720*time.Hour {
		t.Errorf("RefreshTokenTTL = %v, want 720h", cfg.RefreshTokenTTL)
	}
	if cfg.CookieSecure {
		t.Errorf("CookieSecure = true, want false")
	}
	if cfg.CookieDomain != "" {
		t.Errorf("CookieDomain = %q, want empty", cfg.CookieDomain)
	}
	if !reflect.DeepEqual(cfg.CORSAllowedOrigins, []string{"http://localhost:8081"}) {
		t.Errorf("CORSAllowedOrigins = %#v", cfg.CORSAllowedOrigins)
	}
	if cfg.LoginRateLimitPerMinute != 10 {
		t.Errorf("LoginRateLimitPerMinute = %v, want 10", cfg.LoginRateLimitPerMinute)
	}
	if cfg.LoginRateBurst != 5 {
		t.Errorf("LoginRateBurst = %d, want 5", cfg.LoginRateBurst)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 10s", cfg.ShutdownTimeout)
	}
}

func TestLoadAPIRequiresDatabaseAndJWTKey(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{name: "both missing", env: map[string]string{}, want: []string{"DATABASE_URL", "JWT_SIGNING_KEY"}},
		{name: "database missing", env: map[string]string{"JWT_SIGNING_KEY": strings.Repeat("k", 32)}, want: []string{"DATABASE_URL"}},
		{name: "jwt key missing", env: map[string]string{"DATABASE_URL": "postgres://x"}, want: []string{"JWT_SIGNING_KEY"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadAPI(lookupFrom(tc.env))
			if err == nil {
				t.Fatal("LoadAPI returned nil error")
			}
			for _, name := range tc.want {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error = %q, want it to mention %s", err.Error(), name)
				}
			}
		})
	}
}

func TestLoadAPIRejectsWeakJWTKey(t *testing.T) {
	env := validEnv()
	env["JWT_SIGNING_KEY"] = strings.Repeat("k", 31)
	if _, err := LoadAPI(lookupFrom(env)); err == nil || !strings.Contains(err.Error(), "JWT_SIGNING_KEY") {
		t.Fatalf("31-byte key: err = %v, want JWT_SIGNING_KEY error", err)
	}
	env["JWT_SIGNING_KEY"] = strings.Repeat("k", 32)
	if _, err := LoadAPI(lookupFrom(env)); err != nil {
		t.Fatalf("32-byte key: unexpected error %v", err)
	}
}

func TestLoadAPIValidatesValues(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantErr bool
		mention string
	}{
		{name: "bad app env", env: map[string]string{"APP_ENV": "staging"}, wantErr: true, mention: "APP_ENV"},
		{name: "bad access ttl", env: map[string]string{"JWTAccessTTL": "15x"}, wantErr: true, mention: "JWTAccessTTL"},
		{name: "negative access ttl", env: map[string]string{"JWTAccessTTL": "-1m"}, wantErr: true, mention: "JWTAccessTTL"},
		{name: "zero refresh ttl", env: map[string]string{"REFRESH_TOKEN_TTL": "0"}, wantErr: true, mention: "REFRESH_TOKEN_TTL"},
		{name: "bad cookie bool", env: map[string]string{"COOKIE_SECURE": "maybe"}, wantErr: true, mention: "COOKIE_SECURE"},
		{name: "production insecure cookie", env: map[string]string{"APP_ENV": "production", "COOKIE_SECURE": "false"}, wantErr: true, mention: "COOKIE_SECURE"},
		{name: "production secure cookie", env: map[string]string{"APP_ENV": "production", "COOKIE_SECURE": "true"}},
		{name: "wildcard cors", env: map[string]string{"CORS_ALLOWED_ORIGINS": "*"}, wantErr: true, mention: "CORS_ALLOWED_ORIGINS"},
		{name: "ftp origin", env: map[string]string{"CORS_ALLOWED_ORIGINS": "ftp://x"}, wantErr: true, mention: "CORS_ALLOWED_ORIGINS"},
		{name: "empty origin list", env: map[string]string{"CORS_ALLOWED_ORIGINS": ""}, wantErr: true, mention: "CORS_ALLOWED_ORIGINS"},
		{name: "origin with path", env: map[string]string{"CORS_ALLOWED_ORIGINS": "https://a.test/path"}, wantErr: true, mention: "CORS_ALLOWED_ORIGINS"},
		{name: "zero rate", env: map[string]string{"LOGIN_RATE_LIMIT_PER_MINUTE": "0"}, wantErr: true, mention: "LOGIN_RATE_LIMIT_PER_MINUTE"},
		{name: "negative burst", env: map[string]string{"LOGIN_RATE_BURST": "-1"}, wantErr: true, mention: "LOGIN_RATE_BURST"},
		{name: "non numeric burst", env: map[string]string{"LOGIN_RATE_BURST": "abc"}, wantErr: true, mention: "LOGIN_RATE_BURST"},
		{name: "zero shutdown", env: map[string]string{"SHUTDOWN_TIMEOUT": "0s"}, wantErr: true, mention: "SHUTDOWN_TIMEOUT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := validEnv()
			for key, value := range tc.env {
				env[key] = value
			}
			_, err := LoadAPI(lookupFrom(env))
			if tc.wantErr {
				if err == nil {
					t.Fatal("LoadAPI returned nil error, want error")
				}
				if !strings.Contains(err.Error(), tc.mention) {
					t.Errorf("error = %q, want it to mention %s", err.Error(), tc.mention)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadAPI returned error: %v", err)
			}
		})
	}
}

func TestLoadAPIParsesOverrides(t *testing.T) {
	env := validEnv()
	env["APP_ENV"] = "test"
	env["HTTP_ADDR"] = ":9090"
	env["JWTAccessTTL"] = "30m"
	env["REFRESH_TOKEN_TTL"] = "1h"
	env["COOKIE_SECURE"] = "true"
	env["COOKIE_DOMAIN"] = "example.test"
	env["CORS_ALLOWED_ORIGINS"] = "https://a.test, http://localhost:3000"
	env["LOGIN_RATE_LIMIT_PER_MINUTE"] = "2.5"
	env["LOGIN_RATE_BURST"] = "3"
	env["SHUTDOWN_TIMEOUT"] = "5s"

	cfg, err := LoadAPI(lookupFrom(env))
	if err != nil {
		t.Fatalf("LoadAPI returned error: %v", err)
	}
	if cfg.AppEnv != EnvTest {
		t.Errorf("AppEnv = %q, want test", cfg.AppEnv)
	}
	if cfg.HTTPAddr != ":9090" {
		t.Errorf("HTTPAddr = %q", cfg.HTTPAddr)
	}
	if cfg.JWTAccessTTL != 30*time.Minute {
		t.Errorf("JWTAccessTTL = %v", cfg.JWTAccessTTL)
	}
	if cfg.RefreshTokenTTL != time.Hour {
		t.Errorf("RefreshTokenTTL = %v", cfg.RefreshTokenTTL)
	}
	if !cfg.CookieSecure {
		t.Errorf("CookieSecure = false, want true")
	}
	if cfg.CookieDomain != "example.test" {
		t.Errorf("CookieDomain = %q", cfg.CookieDomain)
	}
	wantOrigins := []string{"https://a.test", "http://localhost:3000"}
	if !reflect.DeepEqual(cfg.CORSAllowedOrigins, wantOrigins) {
		t.Errorf("CORSAllowedOrigins = %#v, want %#v", cfg.CORSAllowedOrigins, wantOrigins)
	}
	if cfg.LoginRateLimitPerMinute != 2.5 {
		t.Errorf("LoginRateLimitPerMinute = %v", cfg.LoginRateLimitPerMinute)
	}
	if cfg.LoginRateBurst != 3 {
		t.Errorf("LoginRateBurst = %d", cfg.LoginRateBurst)
	}
	if cfg.ShutdownTimeout != 5*time.Second {
		t.Errorf("ShutdownTimeout = %v", cfg.ShutdownTimeout)
	}
}

func TestLoadDatabase(t *testing.T) {
	if _, err := LoadDatabase(lookupFrom(map[string]string{})); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("missing DATABASE_URL: err = %v", err)
	}
	dsn, err := LoadDatabase(lookupFrom(map[string]string{"DATABASE_URL": "  postgres://x  "}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dsn != "postgres://x" {
		t.Fatalf("dsn = %q, want trimmed URL", dsn)
	}
}
