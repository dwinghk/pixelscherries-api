package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/dbgen"
	"bookingsys/internal/platform/authn"
)

type Repository struct {
	pool    *pgxpool.Pool
	queries *dbgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, queries: dbgen.New(pool)}
}

func timestamptz(value time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: value, Valid: true}
}

func timePtr(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time
	return &t
}

func mapUser(
	id uuid.UUID,
	businessID *uuid.UUID,
	email, passwordHash, name, role, status string,
	lastLoginAt, createdAt, updatedAt pgtype.Timestamptz,
	businessName *string,
	businessActive bool,
	staffID *uuid.UUID,
) User {
	return User{
		ID:             id,
		BusinessID:     businessID,
		BusinessName:   businessName,
		BusinessActive: businessActive,
		StaffID:        staffID,
		Email:          email,
		PasswordHash:   passwordHash,
		Name:           name,
		Role:           authn.Role(role),
		Status:         status,
		LastLoginAt:    timePtr(lastLoginAt),
		CreatedAt:      createdAt.Time,
		UpdatedAt:      updatedAt.Time,
	}
}

func (r *Repository) FindUserByEmail(ctx context.Context, email string) (User, error) {
	row, err := r.queries.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, ErrUserNotFound
		}
		return User{}, fmt.Errorf("identity: find user by email: %w", err)
	}
	return mapUser(
		row.ID, row.BusinessID, row.Email, row.PasswordHash, row.Name, row.Role, row.Status,
		row.LastLoginAt, row.CreatedAt, row.UpdatedAt, row.BusinessName, row.BusinessActive, row.StaffID,
	), nil
}

func (r *Repository) FindUserByID(ctx context.Context, id uuid.UUID) (User, error) {
	row, err := r.queries.GetUserByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, ErrUserNotFound
		}
		return User{}, fmt.Errorf("identity: find user by id: %w", err)
	}
	return mapUser(
		row.ID, row.BusinessID, row.Email, row.PasswordHash, row.Name, row.Role, row.Status,
		row.LastLoginAt, row.CreatedAt, row.UpdatedAt, row.BusinessName, row.BusinessActive, row.StaffID,
	), nil
}

// WithinTx runs fn with a Repository bound to a transaction. The transaction is
// committed only when fn returns nil and rolled back on any error. The pool is
// intentionally nil on the transaction-scoped Repository so nested transactions
// are rejected.
func (r *Repository) WithinTx(ctx context.Context, fn func(tx *Repository) error) error {
	if r.pool == nil {
		return errors.New("identity: nested transactions are not supported")
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("identity: begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	txRepo := &Repository{queries: dbgen.New(tx)}
	if err := fn(txRepo); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("identity: commit transaction: %w", err)
	}
	return nil
}

func (r *Repository) TouchLogin(ctx context.Context, userID uuid.UUID, at time.Time) error {
	if err := r.queries.TouchLogin(ctx, dbgen.TouchLoginParams{
		LoginAt: timestamptz(at),
		UserID:  userID,
	}); err != nil {
		return fmt.Errorf("identity: touch login: %w", err)
	}
	return nil
}

func (r *Repository) CreateSession(ctx context.Context, session Session) error {
	if err := r.queries.CreateSession(ctx, dbgen.CreateSessionParams{
		ID:               session.ID,
		UserID:           session.UserID,
		RefreshTokenHash: session.TokenHash,
		ExpiresAt:        timestamptz(session.ExpiresAt),
		UserAgent:        session.UserAgent,
		Ip:               session.IP,
	}); err != nil {
		return fmt.Errorf("identity: create session: %w", err)
	}
	return nil
}

func (r *Repository) FindSessionByHashForUpdate(ctx context.Context, hash []byte) (Session, error) {
	row, err := r.queries.GetSessionByHashForUpdate(ctx, hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrSessionNotFound
		}
		return Session{}, fmt.Errorf("identity: find session: %w", err)
	}
	return Session{
		ID:        row.ID,
		UserID:    row.UserID,
		TokenHash: row.RefreshTokenHash,
		ExpiresAt: row.ExpiresAt.Time,
		RevokedAt: timePtr(row.RevokedAt),
		UserAgent: row.UserAgent,
		IP:        row.Ip,
		CreatedAt: row.CreatedAt.Time,
	}, nil
}

func (r *Repository) RevokeSession(ctx context.Context, sessionID uuid.UUID, at time.Time) error {
	if err := r.queries.RevokeSession(ctx, dbgen.RevokeSessionParams{
		RevokedAt: timestamptz(at),
		ID:        sessionID,
	}); err != nil {
		return fmt.Errorf("identity: revoke session: %w", err)
	}
	return nil
}

func (r *Repository) RevokeSessionByHash(ctx context.Context, hash []byte, at time.Time) error {
	if err := r.queries.RevokeSessionByHash(ctx, dbgen.RevokeSessionByHashParams{
		RevokedAt:        timestamptz(at),
		RefreshTokenHash: hash,
	}); err != nil {
		return fmt.Errorf("identity: revoke session by hash: %w", err)
	}
	return nil
}
