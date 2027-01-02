package admin

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	ActionBusinessCreated = "business.created"
	ActionPlanChanged     = "business.plan_changed"
	ActionStatusChanged   = "business.status_changed"
	ActionUpdated         = "business.updated"
	ActionDeleted         = "business.deleted"
)

var KnownActions = []string{
	ActionBusinessCreated,
	ActionPlanChanged,
	ActionStatusChanged,
	ActionUpdated,
	ActionDeleted,
}

var (
	ErrForbidden        = errors.New("admin: forbidden")
	ErrBusinessNotFound = errors.New("admin: business not found")
	ErrValidation       = errors.New("admin: validation error")
	ErrConflict         = errors.New("admin: conflict")
)

type CreateBusinessInput struct {
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	Timezone      string `json:"timezone"`
	Currency      string `json:"currency"`
	Plan          string `json:"plan"`
	Phone         string `json:"phone"`
	Whatsapp      string `json:"whatsapp"`
	OwnerName     string `json:"owner_name"`
	OwnerEmail    string `json:"owner_email"`
	OwnerPassword string `json:"owner_password"`
}

type UpdateBusinessInput struct {
	Plan     *string `json:"plan"`
	Status   *string `json:"status"`
	Phone    *string `json:"phone"`
	Whatsapp *string `json:"whatsapp"`
}

type DeleteBusinessInput struct {
	ConfirmName string `json:"confirm_name"`
}

type OverviewCounts struct {
	ActiveBusinesses    int64 `json:"active_businesses"`
	SuspendedBusinesses int64 `json:"suspended_businesses"`
	Clients             int64 `json:"clients"`
	Staff               int64 `json:"staff"`
}

type BusinessFilters struct {
	Query   string
	Status  string
	Page    int
	PerPage int
}

type AuditFilters struct {
	Actor      string
	Action     string
	BusinessID *uuid.UUID
	From       *time.Time
	To         *time.Time
	Page       int
	PerPage    int
}

type BusinessOwner struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

type BusinessSummary struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	Phone      *string   `json:"phone"`
	Whatsapp   *string   `json:"whatsapp"`
	Plan       string    `json:"plan"`
	Status     string    `json:"status"`
	OwnerName  *string   `json:"owner_name"`
	OwnerEmail *string   `json:"owner_email"`
	StaffCount int64     `json:"staff_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type BusinessList struct {
	Items      []BusinessSummary `json:"items"`
	Page       int               `json:"page"`
	PerPage    int               `json:"per_page"`
	Total      int64             `json:"total"`
	TotalPages int               `json:"total_pages"`
}

type BusinessUsage struct {
	Staff    int64 `json:"staff"`
	Services int64 `json:"services"`
	Clients  int64 `json:"clients"`
	Users    int64 `json:"users"`
}

type BusinessDetail struct {
	ID        uuid.UUID      `json:"id"`
	Name      string         `json:"name"`
	Slug      string         `json:"slug"`
	Timezone  string         `json:"timezone"`
	Currency  string         `json:"currency"`
	Plan      string         `json:"plan"`
	Status    string         `json:"status"`
	Phone     *string        `json:"phone"`
	Whatsapp  *string        `json:"whatsapp"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	Owner     *BusinessOwner `json:"owner"`
	Usage     BusinessUsage  `json:"usage"`
}

type AuditEntry struct {
	ID           uuid.UUID       `json:"id"`
	CreatedAt    time.Time       `json:"created_at"`
	ActorName    *string         `json:"actor_name"`
	ActorEmail   *string         `json:"actor_email"`
	Action       string          `json:"action"`
	EntityType   string          `json:"entity_type"`
	EntityID     *uuid.UUID      `json:"entity_id"`
	BusinessID   *uuid.UUID      `json:"business_id"`
	BusinessName *string         `json:"business_name"`
	Metadata     json.RawMessage `json:"metadata"`
	IP           string          `json:"ip"`
}

type AuditList struct {
	Items      []AuditEntry `json:"items"`
	Page       int          `json:"page"`
	PerPage    int          `json:"per_page"`
	Total      int64        `json:"total"`
	TotalPages int          `json:"total_pages"`
}
