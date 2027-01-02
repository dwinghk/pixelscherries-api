package identity

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/httpserver"
)

const (
	maxLoginBodyBytes = 1 << 20
	maxEmailLength    = 254
	maxPasswordBytes  = 1024
)

type HandlerConfig struct {
	RefreshTokenTTL time.Duration
	CookieSecure    bool
	CookieDomain    string
	// Logger is optional; when nil the handler uses slog.Default().
	Logger *slog.Logger
}

type Handler struct {
	svc    *Service
	cfg    HandlerConfig
	logger *slog.Logger
}

func NewHandler(svc *Service, cfg HandlerConfig) *Handler {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{svc: svc, cfg: cfg, logger: logger}
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	return strings.TrimSpace(remoteAddr)
}

func decodeLoginRequest(w http.ResponseWriter, r *http.Request) (LoginRequest, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	var request LoginRequest
	if err := decoder.Decode(&request); err != nil {
		return LoginRequest{}, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return LoginRequest{}, errors.New("identity: multiple JSON values in login request")
		}
		return LoginRequest{}, err
	}
	return request, nil
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.TrimSpace(raw)
	if email == "" || len(email) > maxEmailLength {
		return "", false
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return "", false
	}
	return email, true
}

func (h *Handler) setRefreshCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    value,
		Path:     RefreshCookiePath,
		Domain:   h.cfg.CookieDomain,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    "",
		Path:     RefreshCookiePath,
		Domain:   h.cfg.CookieDomain,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
		HttpOnly: true,
		Secure:   h.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) writeInternalError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	h.logger.Error(
		operation+" failed",
		"error", err,
		"request_id", httpserver.RequestIDFromContext(r.Context()),
	)
	httpserver.WriteError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error.")
}

func (h *Handler) authResponse(result AuthResult) AuthResponse {
	return AuthResponse{
		AccessToken: result.AccessToken,
		TokenType:   "Bearer",
		ExpiresIn:   result.ExpiresIn,
		User:        UserToResponse(result.User),
	}
}

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	request, err := decodeLoginRequest(w, r)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			httpserver.WriteError(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "Request body too large.")
			return
		}
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid request.")
		return
	}

	email, ok := normalizeEmail(request.Email)
	if !ok || request.Password == "" || len(request.Password) > maxPasswordBytes {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid request.")
		return
	}
	requiredRole := authn.Role(request.Role)
	switch requiredRole {
	case "", authn.RoleSuperAdmin, authn.RoleShopAdmin, authn.RoleStaff:
	default:
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid request.")
		return
	}

	result, err := h.svc.LoginForRole(r.Context(), email, request.Password, requiredRole, r.UserAgent(), remoteIP(r.RemoteAddr))
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidCredentials):
			httpserver.WriteError(w, r, http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect.")
		case errors.Is(err, ErrAccountDisabled):
			httpserver.WriteError(w, r, http.StatusForbidden, "account_disabled", "This account is disabled.")
		case errors.Is(err, ErrBusinessUnavailable):
			httpserver.WriteError(w, r, http.StatusForbidden, "business_unavailable", "This business is unavailable.")
		case errors.Is(err, ErrWrongLoginRole):
			httpserver.WriteError(w, r, http.StatusForbidden, "wrong_login_role", "This account cannot sign in from this login page.")
		default:
			h.writeInternalError(w, r, "login", err)
		}
		return
	}

	h.setRefreshCookie(w, result.RefreshToken, int(h.cfg.RefreshTokenTTL.Seconds()))
	httpserver.WriteData(w, http.StatusOK, h.authResponse(result))
}

func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	cookie, err := r.Cookie(RefreshCookieName)
	if err != nil || cookie.Value == "" {
		httpserver.WriteError(w, r, http.StatusUnauthorized, "invalid_refresh_token", "Invalid or expired session.")
		return
	}

	result, err := h.svc.Refresh(r.Context(), cookie.Value, r.UserAgent(), remoteIP(r.RemoteAddr))
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidRefreshToken),
			errors.Is(err, ErrAccountDisabled),
			errors.Is(err, ErrBusinessUnavailable),
			errors.Is(err, ErrUserNotFound):
			httpserver.WriteError(w, r, http.StatusUnauthorized, "invalid_refresh_token", "Invalid or expired session.")
		default:
			h.writeInternalError(w, r, "refresh", err)
		}
		return
	}

	h.setRefreshCookie(w, result.RefreshToken, int(h.cfg.RefreshTokenTTL.Seconds()))
	httpserver.WriteData(w, http.StatusOK, h.authResponse(result))
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if cookie, err := r.Cookie(RefreshCookieName); err == nil && cookie.Value != "" {
		if err := h.svc.Logout(r.Context(), cookie.Value); err != nil {
			// Do not clear the cookie or report success when revocation failed:
			// the refresh token could still be valid server-side, and the user
			// must be able to retry instead of believing they signed out.
			h.writeInternalError(w, r, "logout", err)
			return
		}
	}
	h.clearRefreshCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	principal, ok := authn.PrincipalFromContext(r.Context())
	if !ok {
		httpserver.WriteError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
		return
	}

	user, err := h.svc.Me(r.Context(), principal.UserID)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) || errors.Is(err, ErrBusinessUnavailable) {
			httpserver.WriteError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
			return
		}
		h.writeInternalError(w, r, "me", err)
		return
	}

	httpserver.WriteData(w, http.StatusOK, MeResponse{User: UserToResponse(user)})
}
