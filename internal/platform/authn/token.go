package authn

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

type RefreshToken struct {
	Raw  string
	Hash []byte
}

func NewRefreshToken() (RefreshToken, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return RefreshToken{}, fmt.Errorf("authn: generate refresh token: %w", err)
	}
	raw := base64.RawURLEncoding.EncodeToString(buffer)
	return RefreshToken{Raw: raw, Hash: HashRefreshToken(raw)}, nil
}

func HashRefreshToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}
