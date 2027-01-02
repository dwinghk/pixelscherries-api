package admin

import (
	"context"

	"github.com/google/uuid"
)

type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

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
