package identity

import "errors"

var (
	ErrUserNotFound        = errors.New("identity: user not found")
	ErrSessionNotFound     = errors.New("identity: session not found")
	ErrInvalidCredentials  = errors.New("identity: invalid credentials")
	ErrAccountDisabled     = errors.New("identity: account disabled")
	ErrBusinessUnavailable = errors.New("identity: business unavailable")
	ErrInvalidRefreshToken = errors.New("identity: invalid refresh token")
)
