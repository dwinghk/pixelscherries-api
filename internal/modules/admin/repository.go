package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/dbgen"
)

type Repository struct {
	pool    *pgxpool.Pool
	queries *dbgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, queries: dbgen.New(pool)}
}

func (r *Repository) WithinTx(ctx context.Context, fn func(*Repository) error) error {
	if r.pool == nil {
		return errors.New("admin: nested transactions are not supported")
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("admin: begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()
	txRepo := &Repository{queries: dbgen.New(tx)}
	if err := fn(txRepo); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("admin: commit transaction: %w", err)
	}
	return nil
}

func textValue(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case []byte:
		return string(value)
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}

func optionalText(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (r *Repository) ActorIsActiveSuperAdmin(ctx context.Context, actorID uuid.UUID) (bool, error) {
	active, err := r.queries.AdminActorIsActive(ctx, actorID)
	if err != nil {
		return false, fmt.Errorf("admin: check actor: %w", err)
	}
	return active, nil
}

func (r *Repository) Overview(ctx context.Context) (OverviewCounts, error) {
	row, err := r.queries.AdminOverview(ctx)
	if err != nil {
		return OverviewCounts{}, fmt.Errorf("admin: overview: %w", err)
	}
	return OverviewCounts{
		ActiveBusinesses:    row.ActiveBusinesses,
		SuspendedBusinesses: row.SuspendedBusinesses,
		Clients:             row.Clients,
		Staff:               row.Staff,
	}, nil
}

func (r *Repository) ListBusinesses(ctx context.Context, filters BusinessFilters) ([]BusinessSummary, int64, error) {
	total, err := r.queries.AdminCountBusinesses(ctx, dbgen.AdminCountBusinessesParams{
		Status: filters.Status,
		Query:  filters.Query,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("admin: count businesses: %w", err)
	}
	rows, err := r.queries.AdminListBusinesses(ctx, dbgen.AdminListBusinessesParams{
		Status:      filters.Status,
		Query:       filters.Query,
		OffsetCount: int32((filters.Page - 1) * filters.PerPage),
		LimitCount:  int32(filters.PerPage),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("admin: list businesses: %w", err)
	}
	items := make([]BusinessSummary, 0, len(rows))
	for _, row := range rows {
		items = append(items, BusinessSummary{
			ID:         row.ID,
			Name:       row.Name,
			Slug:       row.Slug,
			Phone:      row.PhoneE164,
			Whatsapp:   row.WhatsappE164,
			Plan:       row.Plan,
			Status:     row.Status,
			OwnerName:  optionalText(row.OwnerName),
			OwnerEmail: optionalText(textValue(row.OwnerEmail)),
			StaffCount: row.StaffCount,
			CreatedAt:  row.CreatedAt.Time,
			UpdatedAt:  row.UpdatedAt.Time,
		})
	}
	return items, total, nil
}

func (r *Repository) GetBusiness(ctx context.Context, businessID uuid.UUID) (BusinessDetail, error) {
	row, err := r.queries.AdminGetBusiness(ctx, businessID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return BusinessDetail{}, ErrBusinessNotFound
		}
		return BusinessDetail{}, fmt.Errorf("admin: get business: %w", err)
	}
	detail := BusinessDetail{
		ID:        row.ID,
		Name:      row.Name,
		Slug:      row.Slug,
		Timezone:  row.Timezone,
		Currency:  row.Currency,
		Plan:      row.Plan,
		Status:    row.Status,
		Phone:     row.PhoneE164,
		Whatsapp:  row.WhatsappE164,
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
		Usage: BusinessUsage{
			Staff:    row.StaffCount,
			Services: row.ServiceCount,
			Clients:  row.ClientCount,
			Users:    row.UserCount,
		},
	}
	if row.OwnerID != uuid.Nil {
		detail.Owner = &BusinessOwner{
			ID:    row.OwnerID,
			Name:  row.OwnerName,
			Email: textValue(row.OwnerEmail),
		}
	}
	return detail, nil
}

func timestamp(value *time.Time) pgtype.Timestamptz {
	if value == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: value.UTC(), Valid: true}
}

func (r *Repository) ListAuditLogs(ctx context.Context, filters AuditFilters) ([]AuditEntry, int64, error) {
	countParams := dbgen.AdminCountAuditLogsParams{
		ActorQuery: filters.Actor,
		Action:     filters.Action,
		BusinessID: filters.BusinessID,
		FromAt:     timestamp(filters.From),
		ToAt:       timestamp(filters.To),
	}
	total, err := r.queries.AdminCountAuditLogs(ctx, countParams)
	if err != nil {
		return nil, 0, fmt.Errorf("admin: count audit logs: %w", err)
	}
	rows, err := r.queries.AdminListAuditLogs(ctx, dbgen.AdminListAuditLogsParams{
		ActorQuery:  filters.Actor,
		Action:      filters.Action,
		BusinessID:  filters.BusinessID,
		FromAt:      timestamp(filters.From),
		ToAt:        timestamp(filters.To),
		OffsetCount: int32((filters.Page - 1) * filters.PerPage),
		LimitCount:  int32(filters.PerPage),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("admin: list audit logs: %w", err)
	}
	items := make([]AuditEntry, 0, len(rows))
	for _, row := range rows {
		items = append(items, AuditEntry{
			ID:           row.ID,
			CreatedAt:    row.CreatedAt.Time,
			ActorName:    optionalText(row.ActorName),
			ActorEmail:   optionalText(textValue(row.ActorEmail)),
			Action:       row.Action,
			EntityType:   row.EntityType,
			EntityID:     row.EntityID,
			BusinessID:   row.BusinessID,
			BusinessName: row.BusinessName,
			Metadata:     json.RawMessage(append([]byte(nil), row.Metadata...)),
			IP:           row.Ip,
		})
	}
	return items, total, nil
}

func (r *Repository) CreateBusiness(ctx context.Context, params dbgen.AdminCreateBusinessParams) error {
	if err := r.queries.AdminCreateBusiness(ctx, params); err != nil {
		return fmt.Errorf("admin: create business: %w", err)
	}
	return nil
}

func (r *Repository) CreateShopAdmin(ctx context.Context, params dbgen.AdminCreateShopAdminParams) error {
	if err := r.queries.AdminCreateShopAdmin(ctx, params); err != nil {
		return fmt.Errorf("admin: create shop admin: %w", err)
	}
	return nil
}

type AuditWrite struct {
	ID          uuid.UUID
	BusinessID  uuid.UUID
	ActorUserID uuid.UUID
	Action      string
	EntityType  string
	EntityID    uuid.UUID
	Metadata    string
	IP          string
}

func (r *Repository) AppendAudit(ctx context.Context, entry AuditWrite) error {
	if err := r.queries.AdminAppendAudit(ctx, dbgen.AdminAppendAuditParams{
		ID:          entry.ID,
		BusinessID:  entry.BusinessID,
		ActorUserID: entry.ActorUserID,
		Action:      entry.Action,
		EntityType:  entry.EntityType,
		EntityID:    entry.EntityID,
		Metadata:    entry.Metadata,
		Ip:          entry.IP,
	}); err != nil {
		return fmt.Errorf("admin: append audit: %w", err)
	}
	return nil
}

type BusinessForUpdate struct {
	ID       uuid.UUID
	Name     string
	Slug     string
	Plan     string
	Status   string
	Phone    *string
	Whatsapp *string
}

func (r *Repository) GetBusinessForUpdate(ctx context.Context, id uuid.UUID) (BusinessForUpdate, error) {
	row, err := r.queries.AdminGetBusinessForUpdate(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return BusinessForUpdate{}, ErrBusinessNotFound
		}
		return BusinessForUpdate{}, fmt.Errorf("admin: lock business: %w", err)
	}
	return BusinessForUpdate{
		ID: row.ID, Name: row.Name, Slug: row.Slug, Plan: row.Plan, Status: row.Status,
		Phone: row.PhoneE164, Whatsapp: row.WhatsappE164,
	}, nil
}

func (r *Repository) UpdateBusiness(ctx context.Context, params dbgen.AdminUpdateBusinessParams) error {
	if err := r.queries.AdminUpdateBusiness(ctx, params); err != nil {
		return fmt.Errorf("admin: update business: %w", err)
	}
	return nil
}

func (r *Repository) RevokeBusinessSessions(ctx context.Context, businessID uuid.UUID, at time.Time) error {
	if err := r.queries.AdminRevokeBusinessSessions(ctx, dbgen.AdminRevokeBusinessSessionsParams{
		RevokedAt:  pgtype.Timestamptz{Time: at, Valid: true},
		BusinessID: businessID,
	}); err != nil {
		return fmt.Errorf("admin: revoke business sessions: %w", err)
	}
	return nil
}

func (r *Repository) DeleteBusiness(ctx context.Context, id uuid.UUID) error {
	if err := r.queries.AdminDeleteBusiness(ctx, id); err != nil {
		return fmt.Errorf("admin: delete business: %w", err)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
