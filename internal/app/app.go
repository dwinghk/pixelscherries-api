package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/config"
	"bookingsys/internal/modules/admin"
	"bookingsys/internal/modules/identity"
	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/clock"
	"bookingsys/internal/platform/httpserver"
	"bookingsys/internal/platform/middleware"
)

type options struct {
	clock  clock.Clock
	logger *slog.Logger
}

type Option func(*options)

func WithClock(clk clock.Clock) Option {
	return func(opts *options) {
		opts.clock = clk
	}
}

func WithLogger(logger *slog.Logger) Option {
	return func(opts *options) {
		opts.logger = logger
	}
}

type App struct {
	pool      *pgxpool.Pool
	handler   http.Handler
	logger    *slog.Logger
	closeOnce sync.Once
}

func New(ctx context.Context, cfg config.Config, opts ...Option) (*App, error) {
	options := options{}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}

	logger := options.logger
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	clk := options.clock
	if clk == nil {
		clk = clock.Real{}
	}

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("app: open database: %w", err)
	}
	pingCtx, cancelPing := context.WithTimeout(ctx, 5*time.Second)
	err = pool.Ping(pingCtx)
	cancelPing()
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("app: ping database: %w", err)
	}

	hasher := authn.NewPasswordHasher()
	issuer := authn.NewTokenIssuer(cfg.JWTSigningKey, cfg.JWTAccessTTL, clk)
	repository := identity.NewRepository(pool)
	service, err := identity.NewService(repository, hasher, issuer, clk, cfg.RefreshTokenTTL)
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("app: build identity service: %w", err)
	}
	identityHandler := identity.NewHandler(service, identity.HandlerConfig{
		RefreshTokenTTL: cfg.RefreshTokenTTL,
		CookieSecure:    cfg.CookieSecure,
		CookieDomain:    cfg.CookieDomain,
		Logger:          logger,
	})
	adminRepository := admin.NewRepository(pool)
	adminService := admin.NewService(adminRepository)
	adminHandler := admin.NewHandler(adminService, logger)

	router := chi.NewRouter()
	router.Use(
		httpserver.RequestID,
		httpserver.RequestLogger(logger),
		httpserver.Recovery(logger),
		httpserver.CORS(cfg.CORSAllowedOrigins),
		httpserver.GuardUnsafeOrigins(cfg.CORSAllowedOrigins),
	)

	router.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		httpserver.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	router.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(pingCtx); err != nil {
			httpserver.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	loginLimiter := httpserver.NewIPRateLimiter(cfg.LoginRateLimitPerMinute, cfg.LoginRateBurst)
	router.Route("/api/v1", func(r chi.Router) {
		r.With(loginLimiter.Middleware).Post("/auth/login", identityHandler.Login)
		r.Post("/auth/refresh", identityHandler.Refresh)
		r.Post("/auth/logout", identityHandler.Logout)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAuth(issuer))
			r.Get("/me", identityHandler.Me)
		})
		r.Route("/admin", func(r chi.Router) {
			r.Use(middleware.RequireAuth(issuer))
			r.Use(middleware.RequireRole(authn.RoleSuperAdmin))
			r.Get("/overview", adminHandler.Overview)
			r.Get("/businesses", adminHandler.ListBusinesses)
			r.Post("/businesses", adminHandler.CreateBusiness)
			r.Get("/businesses/{businessID}", adminHandler.GetBusiness)
			r.Patch("/businesses/{businessID}", adminHandler.UpdateBusiness)
			r.Delete("/businesses/{businessID}", adminHandler.DeleteBusiness)
			r.Get("/audit-logs", adminHandler.ListAuditLogs)
		})
	})
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", "Resource not found.")
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		httpserver.WriteError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
	})

	return &App{
		pool:    pool,
		handler: router,
		logger:  logger,
	}, nil
}

func (a *App) Handler() http.Handler {
	return a.handler
}

func (a *App) Close() {
	a.closeOnce.Do(func() {
		if a.pool != nil {
			a.pool.Close()
		}
	})
}
