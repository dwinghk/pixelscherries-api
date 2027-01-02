package admin

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/httpserver"
)

const (
	defaultPerPage = 20
	maxPerPage     = 100
	// maxPage keeps (page-1)*per_page within the int32 offsets accepted by sqlc.
	maxPage      = (1<<31-1)/maxPerPage + 1
	maxSearchLen = 100
	maxBodyBytes = 1 << 20
)

type Handler struct {
	svc    *Service
	logger *slog.Logger
}

func NewHandler(svc *Service, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{svc: svc, logger: logger}
}

func parsePagination(r *http.Request) (int, int, bool) {
	page := 1
	perPage := defaultPerPage
	if raw := r.URL.Query().Get("page"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxPage {
			return 0, 0, false
		}
		page = value
	}
	if raw := r.URL.Query().Get("per_page"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxPerPage {
			return 0, 0, false
		}
		perPage = value
	}
	return page, perPage, true
}

func (h *Handler) actor(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	principal, ok := authn.PrincipalFromContext(r.Context())
	if !ok {
		httpserver.WriteError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
		return uuid.Nil, false
	}
	return principal.UserID, true
}

func (h *Handler) writeError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, ErrForbidden):
		httpserver.WriteError(w, r, http.StatusForbidden, "forbidden", "You do not have permission to access this resource.")
	case errors.Is(err, ErrValidation):
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid request.")
	case errors.Is(err, ErrConflict):
		httpserver.WriteError(w, r, http.StatusConflict, "conflict", "The business slug or owner email is already in use.")
	case errors.Is(err, ErrBusinessNotFound):
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", "Business not found.")
	default:
		h.logger.Error(operation+" failed", "error", err, "request_id", httpserver.RequestIDFromContext(r.Context()))
		httpserver.WriteError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error.")
	}
}

func (h *Handler) decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	return strings.TrimSpace(remoteAddr)
}

func (h *Handler) writeDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		httpserver.WriteError(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "Request body too large.")
		return
	}
	httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid request.")
}

func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	actorID, ok := h.actor(w, r)
	if !ok {
		return
	}
	counts, err := h.svc.Overview(r.Context(), actorID)
	if err != nil {
		h.writeError(w, r, "admin overview", err)
		return
	}
	httpserver.WriteData(w, http.StatusOK, map[string]any{"counts": counts})
}

func (h *Handler) ListBusinesses(w http.ResponseWriter, r *http.Request) {
	actorID, ok := h.actor(w, r)
	if !ok {
		return
	}
	page, perPage, valid := parsePagination(r)
	if !valid {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid pagination.")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) > maxSearchLen {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Search query is too long.")
		return
	}
	status := r.URL.Query().Get("status")
	if status != "" && status != "active" && status != "suspended" {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid status filter.")
		return
	}
	result, err := h.svc.ListBusinesses(r.Context(), actorID, BusinessFilters{
		Query: query, Status: status, Page: page, PerPage: perPage,
	})
	if err != nil {
		h.writeError(w, r, "admin list businesses", err)
		return
	}
	httpserver.WriteData(w, http.StatusOK, result)
}

func (h *Handler) GetBusiness(w http.ResponseWriter, r *http.Request) {
	actorID, ok := h.actor(w, r)
	if !ok {
		return
	}
	businessID, err := uuid.Parse(chi.URLParam(r, "businessID"))
	if err != nil {
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", "Business not found.")
		return
	}
	business, err := h.svc.GetBusiness(r.Context(), actorID, businessID)
	if err != nil {
		h.writeError(w, r, "admin get business", err)
		return
	}
	httpserver.WriteData(w, http.StatusOK, business)
}

func (h *Handler) CreateBusiness(w http.ResponseWriter, r *http.Request) {
	actorID, ok := h.actor(w, r)
	if !ok {
		return
	}
	var input CreateBusinessInput
	if err := h.decodeJSON(w, r, &input); err != nil {
		h.writeDecodeError(w, r, err)
		return
	}
	business, err := h.svc.CreateBusiness(r.Context(), actorID, input, remoteIP(r.RemoteAddr))
	if err != nil {
		h.writeError(w, r, "admin create business", err)
		return
	}
	httpserver.WriteData(w, http.StatusCreated, business)
}

func (h *Handler) UpdateBusiness(w http.ResponseWriter, r *http.Request) {
	actorID, ok := h.actor(w, r)
	if !ok {
		return
	}
	businessID, err := uuid.Parse(chi.URLParam(r, "businessID"))
	if err != nil {
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", "Business not found.")
		return
	}
	var input UpdateBusinessInput
	if err := h.decodeJSON(w, r, &input); err != nil {
		h.writeDecodeError(w, r, err)
		return
	}
	business, err := h.svc.UpdateBusiness(r.Context(), actorID, businessID, input, remoteIP(r.RemoteAddr))
	if err != nil {
		h.writeError(w, r, "admin update business", err)
		return
	}
	httpserver.WriteData(w, http.StatusOK, business)
}

func (h *Handler) DeleteBusiness(w http.ResponseWriter, r *http.Request) {
	actorID, ok := h.actor(w, r)
	if !ok {
		return
	}
	businessID, err := uuid.Parse(chi.URLParam(r, "businessID"))
	if err != nil {
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", "Business not found.")
		return
	}
	var input DeleteBusinessInput
	if err := h.decodeJSON(w, r, &input); err != nil {
		h.writeDecodeError(w, r, err)
		return
	}
	if err := h.svc.DeleteBusiness(r.Context(), actorID, businessID, input.ConfirmName, remoteIP(r.RemoteAddr)); err != nil {
		h.writeError(w, r, "admin delete business", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseOptionalTime(raw string) (*time.Time, bool) {
	if raw == "" {
		return nil, true
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, false
	}
	value = value.UTC()
	return &value, true
}

func knownAction(action string) bool {
	for _, candidate := range KnownActions {
		if candidate == action {
			return true
		}
	}
	return false
}

func (h *Handler) ListAuditLogs(w http.ResponseWriter, r *http.Request) {
	actorID, ok := h.actor(w, r)
	if !ok {
		return
	}
	page, perPage, valid := parsePagination(r)
	if !valid {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid pagination.")
		return
	}
	actorQuery := strings.TrimSpace(r.URL.Query().Get("actor"))
	if len(actorQuery) > maxSearchLen {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Search query is too long.")
		return
	}
	action := r.URL.Query().Get("action")
	if action != "" && !knownAction(action) {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid audit action.")
		return
	}
	var businessID *uuid.UUID
	if raw := r.URL.Query().Get("business_id"); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid business id.")
			return
		}
		businessID = &parsed
	}
	from, validFrom := parseOptionalTime(r.URL.Query().Get("from"))
	to, validTo := parseOptionalTime(r.URL.Query().Get("to"))
	if !validFrom || !validTo || (from != nil && to != nil && from.After(*to)) {
		httpserver.WriteError(w, r, http.StatusBadRequest, "validation_error", "Invalid date range.")
		return
	}
	result, err := h.svc.ListAuditLogs(r.Context(), actorID, AuditFilters{
		Actor: actorQuery, Action: action, BusinessID: businessID, From: from, To: to,
		Page: page, PerPage: perPage,
	})
	if err != nil {
		h.writeError(w, r, "admin list audit logs", err)
		return
	}
	httpserver.WriteData(w, http.StatusOK, result)
}
