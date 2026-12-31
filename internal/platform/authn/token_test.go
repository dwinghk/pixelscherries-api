package authn

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestRefreshTokenGeneration(t *testing.T) {
	token, err := NewRefreshToken()
	if err != nil {
		t.Fatalf("NewRefreshToken: %v", err)
	}

	decoded, err := base64.RawURLEncoding.DecodeString(token.Raw)
	if err != nil {
		t.Fatalf("Raw is not base64url without padding: %v", err)
	}
	if len(decoded) != 32 {
		t.Fatalf("decoded token length = %d, want 32", len(decoded))
	}
	if len(token.Hash) != 32 {
		t.Fatalf("hash length = %d, want 32", len(token.Hash))
	}
	if !bytes.Equal(token.Hash, HashRefreshToken(token.Raw)) {
		t.Fatal("Hash does not match HashRefreshToken(Raw)")
	}

	second, err := NewRefreshToken()
	if err != nil {
		t.Fatalf("NewRefreshToken (second): %v", err)
	}
	if second.Raw == token.Raw {
		t.Fatal("two generated refresh tokens are identical")
	}
	if !bytes.Equal(second.Hash, HashRefreshToken(second.Raw)) {
		t.Fatal("second token hash does not match its raw value")
	}
}
