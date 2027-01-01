package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/platform/authn"
)

const (
	MinPasswordLength = 12
	maxEmailLength    = 254
	maxPasswordLength = 1024
)

type AdminInput struct {
	Email    string
	Password string
	Name     string
}

// Admin creates the first platform super admin when no super admin exists yet.
// It returns created=false without modifying anything when a super admin is
// already present, so it is safe to run on every deployment.
func Admin(ctx context.Context, pool *pgxpool.Pool, input AdminInput) (bool, error) {
	if pool == nil {
		return false, errors.New("bootstrap: pool is required")
	}

	email := strings.ToLower(strings.TrimSpace(input.Email))
	if email == "" || len(email) > maxEmailLength {
		return false, errors.New("bootstrap: a valid BOOTSTRAP_ADMIN_EMAIL is required")
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return false, errors.New("bootstrap: BOOTSTRAP_ADMIN_EMAIL is not a valid email address")
	}

	if input.Password == "" {
		return false, errors.New("bootstrap: BOOTSTRAP_ADMIN_PASSWORD is required")
	}
	if len(input.Password) < MinPasswordLength {
		return false, fmt.Errorf("bootstrap: BOOTSTRAP_ADMIN_PASSWORD must be at least %d characters", MinPasswordLength)
	}
	if len(input.Password) > maxPasswordLength {
		return false, fmt.Errorf("bootstrap: BOOTSTRAP_ADMIN_PASSWORD must be at most %d bytes", maxPasswordLength)
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = "Super Admin"
	}

	hasher := authn.NewPasswordHasher()
	passwordHash, err := hasher.Hash(input.Password)
	if err != nil {
		return false, fmt.Errorf("bootstrap: hash password: %w", err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return false, fmt.Errorf("bootstrap: generate id: %w", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("bootstrap: begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE role = 'super_admin')`,
	).Scan(&exists); err != nil {
		return false, fmt.Errorf("bootstrap: check existing super admin: %w", err)
	}
	if exists {
		return false, nil
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, NULL, $2::citext, $3, $4, 'super_admin', 'active')`,
		id.String(), email, passwordHash, name,
	); err != nil {
		return false, fmt.Errorf("bootstrap: insert super admin: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("bootstrap: commit: %w", err)
	}
	return true, nil
}
