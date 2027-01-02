package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookingsys/internal/platform/authn"
	"bookingsys/internal/platform/clock"
)

const dummyPassword = "dummy-password-never-used"

type Service struct {
	repo       *Repository
	hasher     *authn.PasswordHasher
	issuer     *authn.TokenIssuer
	clk        clock.Clock
	refreshTTL time.Duration
	dummyHash  string
}

func NewService(
	repo *Repository,
	hasher *authn.PasswordHasher,
	issuer *authn.TokenIssuer,
	clk clock.Clock,
	refreshTTL time.Duration,
) (*Service, error) {
	if repo == nil || hasher == nil || issuer == nil {
		return nil, errors.New("identity: repository, hasher and issuer are required")
	}
	if clk == nil {
		clk = clock.Real{}
	}
	if refreshTTL <= 0 {
		return nil, errors.New("identity: refresh token TTL must be positive")
	}
	dummyHash, err := hasher.Hash(dummyPassword)
	if err != nil {
		return nil, fmt.Errorf("identity: prepare dummy password hash: %w", err)
	}
	return &Service{
		repo:       repo,
		hasher:     hasher,
		issuer:     issuer,
		clk:        clk,
		refreshTTL: refreshTTL,
		dummyHash:  dummyHash,
	}, nil
}

func newSessionID() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("identity: generate session id: %w", err)
	}
	return id, nil
}

func (s *Service) Login(ctx context.Context, email, password, userAgent, ip string) (AuthResult, error) {
	return s.LoginForRole(ctx, email, password, "", userAgent, ip)
}

// LoginForRole optionally restricts the account to the role of the login page
// used by the client. An empty requiredRole preserves unrestricted login.
func (s *Service) LoginForRole(ctx context.Context, email, password string, requiredRole authn.Role, userAgent, ip string) (AuthResult, error) {
	normalized := strings.ToLower(strings.TrimSpace(email))

	user, err := s.repo.FindUserByEmail(ctx, normalized)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			_ = s.hasher.Verify(password, s.dummyHash)
			return AuthResult{}, ErrInvalidCredentials
		}
		return AuthResult{}, fmt.Errorf("identity: find user: %w", err)
	}
	if !s.hasher.Verify(password, user.PasswordHash) {
		return AuthResult{}, ErrInvalidCredentials
	}
	if user.Status != UserStatusActive {
		return AuthResult{}, ErrAccountDisabled
	}
	if user.Role != authn.RoleSuperAdmin && !user.BusinessActive {
		return AuthResult{}, ErrBusinessUnavailable
	}
	if requiredRole != "" && user.Role != requiredRole {
		return AuthResult{}, ErrWrongLoginRole
	}

	now := s.clk.Now()
	refresh, err := authn.NewRefreshToken()
	if err != nil {
		return AuthResult{}, fmt.Errorf("identity: generate refresh token: %w", err)
	}
	sessionID, err := newSessionID()
	if err != nil {
		return AuthResult{}, err
	}
	session := Session{
		ID:        sessionID,
		UserID:    user.ID,
		TokenHash: refresh.Hash,
		ExpiresAt: now.Add(s.refreshTTL),
		UserAgent: userAgent,
		IP:        ip,
	}

	if err := s.repo.WithinTx(ctx, func(tx *Repository) error {
		if err := tx.TouchLogin(ctx, user.ID, now); err != nil {
			return err
		}
		return tx.CreateSession(ctx, session)
	}); err != nil {
		return AuthResult{}, fmt.Errorf("identity: create login session: %w", err)
	}

	accessToken, expiresAt, err := s.issuer.Issue(user.ID, user.Role, user.BusinessID)
	if err != nil {
		return AuthResult{}, fmt.Errorf("identity: issue access token: %w", err)
	}
	user.LastLoginAt = &now

	return AuthResult{
		AccessToken:      accessToken,
		ExpiresIn:        int(expiresAt.Sub(now).Seconds()),
		User:             user,
		RefreshToken:     refresh.Raw,
		RefreshExpiresAt: session.ExpiresAt,
	}, nil
}

func (s *Service) Refresh(ctx context.Context, rawRefreshToken, userAgent, ip string) (AuthResult, error) {
	if rawRefreshToken == "" {
		return AuthResult{}, ErrInvalidRefreshToken
	}

	now := s.clk.Now()
	hash := authn.HashRefreshToken(rawRefreshToken)

	var (
		user             User
		nextRefresh      authn.RefreshToken
		nextRefreshUntil time.Time
		authErr          error
	)

	err := s.repo.WithinTx(ctx, func(tx *Repository) error {
		session, err := tx.FindSessionByHashForUpdate(ctx, hash)
		if err != nil {
			if errors.Is(err, ErrSessionNotFound) {
				authErr = ErrInvalidRefreshToken
				return nil
			}
			return err
		}
		if session.RevokedAt != nil || !session.ExpiresAt.After(now) {
			authErr = ErrInvalidRefreshToken
			return nil
		}

		foundUser, err := tx.FindUserByID(ctx, session.UserID)
		if err != nil {
			if errors.Is(err, ErrUserNotFound) {
				if err := tx.RevokeSession(ctx, session.ID, now); err != nil {
					return err
				}
				authErr = ErrInvalidRefreshToken
				return nil
			}
			return err
		}
		if foundUser.Status != UserStatusActive {
			if err := tx.RevokeSession(ctx, session.ID, now); err != nil {
				return err
			}
			authErr = ErrInvalidRefreshToken
			return nil
		}
		if foundUser.Role != authn.RoleSuperAdmin && !foundUser.BusinessActive {
			if err := tx.RevokeSession(ctx, session.ID, now); err != nil {
				return err
			}
			authErr = ErrBusinessUnavailable
			return nil
		}

		nextRefresh, err = authn.NewRefreshToken()
		if err != nil {
			return fmt.Errorf("identity: generate refresh token: %w", err)
		}
		newSessionIDValue, err := newSessionID()
		if err != nil {
			return err
		}
		nextRefreshUntil = now.Add(s.refreshTTL)

		if err := tx.RevokeSession(ctx, session.ID, now); err != nil {
			return err
		}
		if err := tx.CreateSession(ctx, Session{
			ID:        newSessionIDValue,
			UserID:    foundUser.ID,
			TokenHash: nextRefresh.Hash,
			ExpiresAt: nextRefreshUntil,
			UserAgent: userAgent,
			IP:        ip,
		}); err != nil {
			return err
		}
		user = foundUser
		return nil
	})
	if err != nil {
		return AuthResult{}, fmt.Errorf("identity: rotate refresh session: %w", err)
	}
	if authErr != nil {
		return AuthResult{}, authErr
	}

	accessToken, expiresAt, err := s.issuer.Issue(user.ID, user.Role, user.BusinessID)
	if err != nil {
		return AuthResult{}, fmt.Errorf("identity: issue access token: %w", err)
	}
	return AuthResult{
		AccessToken:      accessToken,
		ExpiresIn:        int(expiresAt.Sub(now).Seconds()),
		User:             user,
		RefreshToken:     nextRefresh.Raw,
		RefreshExpiresAt: nextRefreshUntil,
	}, nil
}

func (s *Service) Logout(ctx context.Context, rawRefreshToken string) error {
	if rawRefreshToken == "" {
		return nil
	}
	if err := s.repo.RevokeSessionByHash(ctx, authn.HashRefreshToken(rawRefreshToken), s.clk.Now()); err != nil {
		return fmt.Errorf("identity: logout: %w", err)
	}
	return nil
}

func (s *Service) Me(ctx context.Context, userID uuid.UUID) (User, error) {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return User{}, ErrUserNotFound
		}
		return User{}, fmt.Errorf("identity: find user: %w", err)
	}
	if user.Status != UserStatusActive {
		return User{}, ErrUserNotFound
	}
	if user.Role != authn.RoleSuperAdmin && !user.BusinessActive {
		return User{}, ErrBusinessUnavailable
	}
	return user, nil
}
