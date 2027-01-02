package admin

import (
	"context"
	"encoding/json"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"bookingsys/internal/dbgen"
	"bookingsys/internal/platform/authn"
)

type Service struct {
	repo   *Repository
	hasher *authn.PasswordHasher
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo, hasher: authn.NewPasswordHasher()}
}

var (
	slugPattern     = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	planPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	phonePattern    = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

func (s *Service) authorize(ctx context.Context, actorID uuid.UUID) error {
	active, err := s.repo.ActorIsActiveSuperAdmin(ctx, actorID)
	if err != nil {
		return err
	}
	if !active {
		return ErrForbidden
	}
	return nil
}

func (s *Service) Overview(ctx context.Context, actorID uuid.UUID) (OverviewCounts, error) {
	if err := s.authorize(ctx, actorID); err != nil {
		return OverviewCounts{}, err
	}
	return s.repo.Overview(ctx)
}

func (s *Service) ListBusinesses(ctx context.Context, actorID uuid.UUID, filters BusinessFilters) (BusinessList, error) {
	if err := s.authorize(ctx, actorID); err != nil {
		return BusinessList{}, err
	}
	items, total, err := s.repo.ListBusinesses(ctx, filters)
	if err != nil {
		return BusinessList{}, err
	}
	totalPages := int((total + int64(filters.PerPage) - 1) / int64(filters.PerPage))
	return BusinessList{
		Items:      items,
		Page:       filters.Page,
		PerPage:    filters.PerPage,
		Total:      total,
		TotalPages: totalPages,
	}, nil
}

func (s *Service) GetBusiness(ctx context.Context, actorID, businessID uuid.UUID) (BusinessDetail, error) {
	if err := s.authorize(ctx, actorID); err != nil {
		return BusinessDetail{}, err
	}
	return s.repo.GetBusiness(ctx, businessID)
}

func (s *Service) ListAuditLogs(ctx context.Context, actorID uuid.UUID, filters AuditFilters) (AuditList, error) {
	if err := s.authorize(ctx, actorID); err != nil {
		return AuditList{}, err
	}
	items, total, err := s.repo.ListAuditLogs(ctx, filters)
	if err != nil {
		return AuditList{}, err
	}
	totalPages := int((total + int64(filters.PerPage) - 1) / int64(filters.PerPage))
	return AuditList{
		Items:      items,
		Page:       filters.Page,
		PerPage:    filters.PerPage,
		Total:      total,
		TotalPages: totalPages,
	}, nil
}

type createValues struct {
	name, slug, timezone, currency, plan, phone, whatsapp,
	ownerName, ownerEmail, ownerPassword string
}

func validateName(value string, max int) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > max {
		return "", ErrValidation
	}
	return trimmed, nil
}

func normalizeCreateInput(input CreateBusinessInput) (createValues, error) {
	values := createValues{
		timezone: input.Timezone,
		currency: input.Currency,
		plan:     input.Plan,
		phone:    input.Phone,
		whatsapp: input.Whatsapp,
	}
	var err error
	if values.name, err = validateName(input.Name, 200); err != nil {
		return createValues{}, err
	}
	if values.ownerName, err = validateName(input.OwnerName, 200); err != nil {
		return createValues{}, err
	}
	values.slug = strings.ToLower(strings.TrimSpace(input.Slug))
	if values.slug == "" || len(values.slug) > 80 || !slugPattern.MatchString(values.slug) {
		return createValues{}, ErrValidation
	}
	if values.timezone == "" {
		values.timezone = "Asia/Hong_Kong"
	}
	if _, err := time.LoadLocation(values.timezone); err != nil {
		return createValues{}, ErrValidation
	}
	values.currency = strings.ToUpper(strings.TrimSpace(input.Currency))
	if values.currency == "" {
		values.currency = "HKD"
	}
	if !currencyPattern.MatchString(values.currency) {
		return createValues{}, ErrValidation
	}
	values.plan = strings.ToLower(strings.TrimSpace(input.Plan))
	if values.plan == "" {
		values.plan = "starter"
	}
	if !planPattern.MatchString(values.plan) {
		return createValues{}, ErrValidation
	}
	values.phone = strings.TrimSpace(input.Phone)
	values.whatsapp = strings.TrimSpace(input.Whatsapp)
	if !phonePattern.MatchString(values.phone) || !phonePattern.MatchString(values.whatsapp) {
		return createValues{}, ErrValidation
	}
	email := strings.ToLower(strings.TrimSpace(input.OwnerEmail))
	if email == "" || len(email) > 254 {
		return createValues{}, ErrValidation
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return createValues{}, ErrValidation
	}
	values.ownerEmail = email
	if len(input.OwnerPassword) < 12 || len(input.OwnerPassword) > 1024 {
		return createValues{}, ErrValidation
	}
	values.ownerPassword = input.OwnerPassword
	return values, nil
}

func validateContact(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !phonePattern.MatchString(value) {
		return "", ErrValidation
	}
	return value, nil
}

func (s *Service) CreateBusiness(ctx context.Context, actorID uuid.UUID, input CreateBusinessInput, ip string) (BusinessDetail, error) {
	if err := s.authorize(ctx, actorID); err != nil {
		return BusinessDetail{}, err
	}
	values, err := normalizeCreateInput(input)
	if err != nil {
		return BusinessDetail{}, err
	}
	passwordHash, err := s.hasher.Hash(values.ownerPassword)
	if err != nil {
		return BusinessDetail{}, err
	}
	businessID, err := uuid.NewV7()
	if err != nil {
		return BusinessDetail{}, err
	}
	ownerID, err := uuid.NewV7()
	if err != nil {
		return BusinessDetail{}, err
	}
	auditID, err := uuid.NewV7()
	if err != nil {
		return BusinessDetail{}, err
	}
	metadata, err := json.Marshal(map[string]any{
		"business_name": values.name,
		"slug":          values.slug,
		"owner_user_id": ownerID.String(),
		"owner_email":   values.ownerEmail,
		"plan":          values.plan,
		"status":        "active",
	})
	if err != nil {
		return BusinessDetail{}, err
	}
	var detail BusinessDetail
	err = s.repo.WithinTx(ctx, func(tx *Repository) error {
		if err := tx.CreateBusiness(ctx, dbgen.AdminCreateBusinessParams{
			ID: businessID, Name: values.name, Slug: values.slug, Timezone: values.timezone,
			Currency: values.currency, Plan: values.plan, Phone: values.phone, Whatsapp: values.whatsapp,
		}); err != nil {
			return err
		}
		if err := tx.CreateShopAdmin(ctx, dbgen.AdminCreateShopAdminParams{
			ID: ownerID, BusinessID: businessID, Email: values.ownerEmail,
			PasswordHash: passwordHash, Name: values.ownerName,
		}); err != nil {
			return err
		}
		if err := tx.AppendAudit(ctx, AuditWrite{
			ID: auditID, BusinessID: businessID, ActorUserID: actorID,
			Action: ActionBusinessCreated, EntityType: "business", EntityID: businessID,
			Metadata: string(metadata), IP: ip,
		}); err != nil {
			return err
		}
		created, err := tx.GetBusiness(ctx, businessID)
		if err != nil {
			return err
		}
		detail = created
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return BusinessDetail{}, ErrConflict
		}
		return BusinessDetail{}, err
	}
	return detail, nil
}

func normalizePatch(input UpdateBusinessInput) (UpdateBusinessInput, error) {
	if input.Plan == nil && input.Status == nil && input.Phone == nil && input.Whatsapp == nil {
		return UpdateBusinessInput{}, ErrValidation
	}
	var normalized UpdateBusinessInput
	if input.Plan != nil {
		plan := strings.ToLower(strings.TrimSpace(*input.Plan))
		if !planPattern.MatchString(plan) {
			return UpdateBusinessInput{}, ErrValidation
		}
		normalized.Plan = &plan
	}
	if input.Status != nil {
		status := strings.TrimSpace(*input.Status)
		if status != "active" && status != "suspended" {
			return UpdateBusinessInput{}, ErrValidation
		}
		normalized.Status = &status
	}
	if input.Phone != nil {
		phone, err := validateContact(*input.Phone)
		if err != nil {
			return UpdateBusinessInput{}, err
		}
		normalized.Phone = &phone
	}
	if input.Whatsapp != nil {
		whatsapp, err := validateContact(*input.Whatsapp)
		if err != nil {
			return UpdateBusinessInput{}, err
		}
		normalized.Whatsapp = &whatsapp
	}
	return normalized, nil
}

func differentText(current *string, next *string) bool {
	return next != nil && (current == nil || *current != *next)
}

func (s *Service) UpdateBusiness(ctx context.Context, actorID, businessID uuid.UUID, input UpdateBusinessInput, ip string) (BusinessDetail, error) {
	if err := s.authorize(ctx, actorID); err != nil {
		return BusinessDetail{}, err
	}
	input, err := normalizePatch(input)
	if err != nil {
		return BusinessDetail{}, err
	}
	now := time.Now().UTC()
	var detail BusinessDetail
	err = s.repo.WithinTx(ctx, func(tx *Repository) error {
		current, err := tx.GetBusinessForUpdate(ctx, businessID)
		if err != nil {
			return err
		}
		finalPlan, finalStatus := current.Plan, current.Status
		finalPhone, finalWhatsapp := current.Phone, current.Whatsapp
		planChanged, statusChanged := false, false
		fields := make([]string, 0, 2)
		if input.Plan != nil && *input.Plan != current.Plan {
			finalPlan = *input.Plan
			planChanged = true
		}
		if input.Status != nil && *input.Status != current.Status {
			finalStatus = *input.Status
			statusChanged = true
		}
		if differentText(current.Phone, input.Phone) {
			finalPhone = input.Phone
			fields = append(fields, "phone")
		}
		if differentText(current.Whatsapp, input.Whatsapp) {
			finalWhatsapp = input.Whatsapp
			fields = append(fields, "whatsapp")
		}
		if !planChanged && !statusChanged && len(fields) == 0 {
			unchanged, err := tx.GetBusiness(ctx, businessID)
			if err != nil {
				return err
			}
			detail = unchanged
			return nil
		}
		if err := tx.UpdateBusiness(ctx, dbgen.AdminUpdateBusinessParams{
			Plan: finalPlan, Status: finalStatus, Phone: finalPhone, Whatsapp: finalWhatsapp,
			UpdatedAt: pgtype.Timestamptz{Time: now, Valid: true}, ID: businessID,
		}); err != nil {
			return err
		}
		if statusChanged && finalStatus == "suspended" {
			if err := tx.RevokeBusinessSessions(ctx, businessID, now); err != nil {
				return err
			}
		}
		appendAction := func(action string, metadata map[string]any) error {
			// Snapshot the company identity so retained audit rows stay readable
			// after the company is deleted and audit_logs.business_id becomes NULL.
			metadata["business_name"] = current.Name
			metadata["slug"] = current.Slug
			body, err := json.Marshal(metadata)
			if err != nil {
				return err
			}
			auditID, err := uuid.NewV7()
			if err != nil {
				return err
			}
			return tx.AppendAudit(ctx, AuditWrite{
				ID: auditID, BusinessID: businessID, ActorUserID: actorID,
				Action: action, EntityType: "business", EntityID: businessID,
				Metadata: string(body), IP: ip,
			})
		}
		if planChanged {
			if err := appendAction(ActionPlanChanged, map[string]any{"from": current.Plan, "to": finalPlan}); err != nil {
				return err
			}
		}
		if statusChanged {
			if err := appendAction(ActionStatusChanged, map[string]any{"from": current.Status, "to": finalStatus}); err != nil {
				return err
			}
		}
		if len(fields) > 0 {
			if err := appendAction(ActionUpdated, map[string]any{"fields": fields}); err != nil {
				return err
			}
		}
		updated, err := tx.GetBusiness(ctx, businessID)
		if err != nil {
			return err
		}
		detail = updated
		return nil
	})
	if err != nil {
		return BusinessDetail{}, err
	}
	return detail, nil
}

func (s *Service) DeleteBusiness(ctx context.Context, actorID, businessID uuid.UUID, confirmName, ip string) error {
	if err := s.authorize(ctx, actorID); err != nil {
		return err
	}
	return s.repo.WithinTx(ctx, func(tx *Repository) error {
		current, err := tx.GetBusinessForUpdate(ctx, businessID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(confirmName) != current.Name {
			return ErrValidation
		}
		metadata, err := json.Marshal(map[string]any{
			"business_name": current.Name,
			"slug":          current.Slug,
			"plan":          current.Plan,
			"status":        current.Status,
		})
		if err != nil {
			return err
		}
		auditID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		if err := tx.AppendAudit(ctx, AuditWrite{
			ID: auditID, BusinessID: businessID, ActorUserID: actorID,
			Action: ActionDeleted, EntityType: "business", EntityID: businessID,
			Metadata: string(metadata), IP: ip,
		}); err != nil {
			return err
		}
		return tx.DeleteBusiness(ctx, businessID)
	})
}
