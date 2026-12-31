package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Env string

const (
	EnvDevelopment Env = "development"
	EnvTest        Env = "test"
	EnvProduction  Env = "production"
)

type Config struct {
	AppEnv                  Env
	DatabaseURL             string
	HTTPAddr                string
	JWTSigningKey           string
	JWTAccessTTL            time.Duration
	RefreshTokenTTL         time.Duration
	CookieSecure            bool
	CookieDomain            string
	CORSAllowedOrigins      []string
	LoginRateLimitPerMinute float64
	LoginRateBurst          int
	ShutdownTimeout         time.Duration
}

type envReader struct {
	lookup func(string) (string, bool)
}

func (r envReader) value(key string) (string, bool) {
	raw, ok := r.lookup(key)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(raw), true
}

func LoadAPI(lookup func(string) (string, bool)) (Config, error) {
	env := envReader{lookup: lookup}
	var errs []error
	add := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}

	cfg := Config{
		AppEnv:                  EnvDevelopment,
		HTTPAddr:                ":8080",
		JWTAccessTTL:            15 * time.Minute,
		RefreshTokenTTL:         720 * time.Hour,
		CORSAllowedOrigins:      []string{"http://localhost:5173"},
		LoginRateLimitPerMinute: 10,
		LoginRateBurst:          5,
		ShutdownTimeout:         10 * time.Second,
	}

	if value, ok := env.value("APP_ENV"); ok {
		envName := Env(value)
		switch envName {
		case EnvDevelopment, EnvTest, EnvProduction:
			cfg.AppEnv = envName
		default:
			add(fmt.Errorf("APP_ENV: must be one of development, test, production (got %q)", value))
		}
	}

	if value, ok := env.value("DATABASE_URL"); ok && value != "" {
		cfg.DatabaseURL = value
	} else {
		add(errors.New("DATABASE_URL: is required"))
	}

	if value, ok := env.value("JWT_SIGNING_KEY"); ok && value != "" {
		cfg.JWTSigningKey = value
		if len(value) < 32 {
			add(fmt.Errorf("JWT_SIGNING_KEY: must be at least 32 bytes (got %d)", len(value)))
		}
	} else {
		add(errors.New("JWT_SIGNING_KEY: is required"))
	}

	if value, ok := env.value("HTTP_ADDR"); ok && value != "" {
		cfg.HTTPAddr = value
	}

	if value, ok := env.value("COOKIE_SECURE"); ok {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			add(fmt.Errorf("COOKIE_SECURE: must be a boolean (got %q)", value))
		} else {
			cfg.CookieSecure = parsed
		}
	}

	if value, ok := env.value("COOKIE_DOMAIN"); ok {
		cfg.CookieDomain = value
	}

	if value, ok := env.value("CORS_ALLOWED_ORIGINS"); ok {
		origins, originErrors := parseOrigins(value)
		for _, err := range originErrors {
			add(err)
		}
		if len(origins) > 0 {
			cfg.CORSAllowedOrigins = origins
		}
	}

	cfg.JWTAccessTTL = parseDuration(env, "JWTAccessTTL", cfg.JWTAccessTTL, &errs)
	cfg.RefreshTokenTTL = parseDuration(env, "REFRESH_TOKEN_TTL", cfg.RefreshTokenTTL, &errs)
	cfg.ShutdownTimeout = parseDuration(env, "SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout, &errs)

	if value, ok := env.value("LOGIN_RATE_LIMIT_PER_MINUTE"); ok {
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
			add(fmt.Errorf("LOGIN_RATE_LIMIT_PER_MINUTE: must be a positive number (got %q)", value))
		} else {
			cfg.LoginRateLimitPerMinute = parsed
		}
	}

	if value, ok := env.value("LOGIN_RATE_BURST"); ok {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed <= 0 {
			add(fmt.Errorf("LOGIN_RATE_BURST: must be a positive integer (got %q)", value))
		} else {
			cfg.LoginRateBurst = parsed
		}
	}

	if cfg.AppEnv == EnvProduction && !cfg.CookieSecure {
		add(errors.New("COOKIE_SECURE: must be true when APP_ENV=production"))
	}

	return cfg, errors.Join(errs...)
}

func LoadDatabase(lookup func(string) (string, bool)) (string, error) {
	env := envReader{lookup: lookup}
	value, ok := env.value("DATABASE_URL")
	if !ok || value == "" {
		return "", errors.New("DATABASE_URL: is required")
	}
	return value, nil
}

func parseDuration(env envReader, key string, fallback time.Duration, errs *[]error) time.Duration {
	value, ok := env.value(key)
	if !ok {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		*errs = append(*errs, fmt.Errorf("%s: must be a positive duration (got %q)", key, value))
		return fallback
	}
	return parsed
}

func parseOrigins(value string) ([]string, []error) {
	var errs []error
	var origins []string
	for _, part := range strings.Split(value, ",") {
		origin := strings.TrimSpace(part)
		if origin == "" {
			errs = append(errs, fmt.Errorf("CORS_ALLOWED_ORIGINS: contains an empty origin in %q", value))
			continue
		}
		parsed, err := url.Parse(origin)
		if err != nil ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") ||
			parsed.Host == "" ||
			parsed.Path != "" ||
			parsed.RawQuery != "" ||
			parsed.Fragment != "" ||
			parsed.User != nil ||
			strings.Contains(origin, "*") {
			errs = append(errs, fmt.Errorf("CORS_ALLOWED_ORIGINS: invalid origin %q", origin))
			continue
		}
		origins = append(origins, origin)
	}
	if len(origins) == 0 && len(errs) == 0 {
		errs = append(errs, fmt.Errorf("CORS_ALLOWED_ORIGINS: must contain at least one origin"))
	}
	return origins, errs
}
