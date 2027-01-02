package identity

import (
	"time"

	"github.com/google/uuid"

	"bookingsys/internal/platform/authn"
)

const (
	UserStatusActive   = "active"
	UserStatusInvited  = "invited"
	UserStatusDisabled = "disabled"
)

type User struct {
	ID             uuid.UUID
	BusinessID     *uuid.UUID
	BusinessName   *string
	BusinessActive bool
	StaffID        *uuid.UUID
	Email          string
	PasswordHash   string
	Name           string
	Role           authn.Role
	Status         string
	LastLoginAt    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Session struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	TokenHash []byte
	ExpiresAt time.Time
	RevokedAt *time.Time
	UserAgent string
	IP        string
	CreatedAt time.Time
}

type AuthResult struct {
	AccessToken      string
	ExpiresIn        int
	User             User
	RefreshToken     string
	RefreshExpiresAt time.Time
}
