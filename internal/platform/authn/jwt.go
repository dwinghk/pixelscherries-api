package authn

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"bookingsys/internal/platform/clock"
)

type Role string

const (
	RoleSuperAdmin Role = "super_admin"
	RoleShopAdmin  Role = "shop_admin"
	RoleStaff      Role = "staff"
)

type Principal struct {
	UserID     uuid.UUID
	Role       Role
	BusinessID *uuid.UUID
}

type AccessClaims struct {
	UserID     uuid.UUID
	Role       Role
	BusinessID *uuid.UUID
	JTI        uuid.UUID
	IssuedAt   time.Time
	ExpiresAt  time.Time
}

var ErrInvalidToken = errors.New("authn: invalid token")

const (
	tokenIssuer = "bookingsys-api"
	tokenMethod = "HS256"
)

type accessTokenClaims struct {
	Role       Role    `json:"role"`
	BusinessID *string `json:"business_id"`
	jwt.RegisteredClaims
}

type TokenIssuer struct {
	key []byte
	ttl time.Duration
	clk clock.Clock
}

func NewTokenIssuer(signingKey string, ttl time.Duration, clk clock.Clock) *TokenIssuer {
	if clk == nil {
		clk = clock.Real{}
	}
	return &TokenIssuer{key: []byte(signingKey), ttl: ttl, clk: clk}
}

func (i *TokenIssuer) TTL() time.Duration {
	return i.ttl
}

func (i *TokenIssuer) Issue(userID uuid.UUID, role Role, businessID *uuid.UUID) (string, time.Time, error) {
	now := i.clk.Now().UTC()
	expiresAt := now.Add(i.ttl)

	jti, err := uuid.NewV7()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("authn: generate token id: %w", err)
	}

	claims := accessTokenClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   userID.String(),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(now),
			ID:        jti.String(),
		},
	}
	if businessID != nil {
		value := businessID.String()
		claims.BusinessID = &value
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(i.key)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("authn: sign access token: %w", err)
	}
	return signed, expiresAt, nil
}

func (i *TokenIssuer) Parse(token string) (AccessClaims, error) {
	var claims accessTokenClaims
	parsed, err := jwt.ParseWithClaims(
		token,
		&claims,
		func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, ErrInvalidToken
			}
			return i.key, nil
		},
		jwt.WithValidMethods([]string{tokenMethod}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithTimeFunc(i.clk.Now),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || parsed == nil || !parsed.Valid {
		return AccessClaims{}, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return AccessClaims{}, fmt.Errorf("%w: subject is not a UUID", ErrInvalidToken)
	}
	jti, err := uuid.Parse(claims.ID)
	if err != nil {
		return AccessClaims{}, fmt.Errorf("%w: jti is not a UUID", ErrInvalidToken)
	}
	if !isKnownRole(claims.Role) {
		return AccessClaims{}, fmt.Errorf("%w: unknown role", ErrInvalidToken)
	}
	if claims.ExpiresAt == nil || claims.IssuedAt == nil {
		return AccessClaims{}, fmt.Errorf("%w: missing timestamps", ErrInvalidToken)
	}

	var businessID *uuid.UUID
	if claims.BusinessID != nil {
		parsedBusinessID, err := uuid.Parse(*claims.BusinessID)
		if err != nil {
			return AccessClaims{}, fmt.Errorf("%w: business_id is not a UUID", ErrInvalidToken)
		}
		businessID = &parsedBusinessID
	}

	return AccessClaims{
		UserID:     userID,
		Role:       claims.Role,
		BusinessID: businessID,
		JTI:        jti,
		IssuedAt:   claims.IssuedAt.Time.UTC(),
		ExpiresAt:  claims.ExpiresAt.Time.UTC(),
	}, nil
}

func isKnownRole(role Role) bool {
	switch role {
	case RoleSuperAdmin, RoleShopAdmin, RoleStaff:
		return true
	default:
		return false
	}
}
