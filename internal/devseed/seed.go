package devseed

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/platform/authn"
)

const (
	BusinessName = "Serenity Massage"
	BusinessSlug = "serenity-massage"
	DevPassword  = "password"
)

type userSeed struct {
	email      string
	name       string
	role       string
	superAdmin bool
}

func newID() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("devseed: generate id: %w", err)
	}
	return id, nil
}

// Seed inserts the development shop and accounts. It is idempotent: existing
// rows are left untouched, including their password hashes.
func Seed(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return errors.New("devseed: pool is required")
	}

	hasher := authn.NewPasswordHasher()
	passwordHash, err := hasher.Hash(DevPassword)
	if err != nil {
		return fmt.Errorf("devseed: hash dev password: %w", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("devseed: begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	newBusinessID, err := newID()
	if err != nil {
		return err
	}
	var businessID uuid.UUID
	err = tx.QueryRow(ctx,
		`INSERT INTO businesses (id, name, slug, timezone, currency)
		 VALUES ($1::uuid, $2, $3, 'Asia/Hong_Kong', 'HKD')
		 ON CONFLICT (slug) DO NOTHING
		 RETURNING id`,
		newBusinessID.String(), BusinessName, BusinessSlug,
	).Scan(&businessID)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.QueryRow(ctx,
			`SELECT id FROM businesses WHERE slug = $1`, BusinessSlug,
		).Scan(&businessID); err != nil {
			return fmt.Errorf("devseed: select existing business: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("devseed: insert business: %w", err)
	}

	users := []userSeed{
		{email: "admin@serenity.hk", name: "May Wong", role: "shop_admin"},
		{email: "staff@serenity.hk", name: "Mei Chan", role: "staff"},
		{email: "super@platform.hk", name: "Kelvin Ho", role: "super_admin", superAdmin: true},
	}
	for _, spec := range users {
		id, err := newID()
		if err != nil {
			return err
		}
		var businessArg any
		if !spec.superAdmin {
			businessArg = businessID.String()
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
			 VALUES ($1::uuid, $2::uuid, $3::citext, $4, $5, $6, 'active')
			 ON CONFLICT (email) DO NOTHING`,
			id.String(), businessArg, spec.email, passwordHash, spec.name, spec.role,
		); err != nil {
			return fmt.Errorf("devseed: insert user %s: %w", spec.email, err)
		}
	}

	var meiUserID uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT id FROM users WHERE email = $1::citext`, "staff@serenity.hk",
	).Scan(&meiUserID); err != nil {
		return fmt.Errorf("devseed: select Mei login: %w", err)
	}
	staffID, err := newID()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO staff (id, business_id, user_id, display_name, is_bookable)
		 SELECT $1::uuid, $2::uuid, $3::uuid, 'Mei Chan', true
		 WHERE NOT EXISTS (SELECT 1 FROM staff WHERE user_id = $3::uuid)`,
		staffID.String(), businessID.String(), meiUserID.String(),
	); err != nil {
		return fmt.Errorf("devseed: insert Mei staff profile: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("devseed: commit: %w", err)
	}
	return nil
}
