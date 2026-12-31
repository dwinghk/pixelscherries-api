package authn

import (
	"strings"
	"testing"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hasher := NewPasswordHasher()
	const password = "correct horse battery staple"

	encoded, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("encoded hash has unexpected PHC prefix: %q", encoded)
	}
	if !hasher.Verify(password, encoded) {
		t.Error("Verify rejected the correct password")
	}
	if hasher.Verify("wrong password", encoded) {
		t.Error("Verify accepted a wrong password")
	}

	second, err := hasher.Hash(password)
	if err != nil {
		t.Fatalf("Hash (second): %v", err)
	}
	if second == encoded {
		t.Error("two hashes of the same password are identical; salt is not random")
	}
	if !hasher.Verify(password, second) {
		t.Error("Verify rejected the second hash of the correct password")
	}
}

func TestPasswordHasherRejectsMalformedAndDifferentHashes(t *testing.T) {
	hasher := NewPasswordHasher()
	encoded, err := hasher.Hash("secret")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	differentParams := strings.Replace(encoded, "t=3", "t=2", 1)
	cases := map[string]string{
		"empty":            "",
		"not a hash":       "not-a-hash",
		"truncated":        "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA",
		"bad number":       "$argon2id$v=19$m=abc,t=3,p=2$c2FsdA$aGFzaA",
		"different params": differentParams,
	}
	for name, malformed := range cases {
		if hasher.Verify("secret", malformed) {
			t.Errorf("%s: Verify accepted %q", name, malformed)
		}
	}
	if hasher.Verify("another password", encoded) {
		t.Error("Verify accepted a different password for a valid hash")
	}
}

func TestPasswordHasherAllowsEmptyPassword(t *testing.T) {
	hasher := NewPasswordHasher()
	encoded, err := hasher.Hash("")
	if err != nil {
		t.Fatalf("Hash(empty): %v", err)
	}
	if !hasher.Verify("", encoded) {
		t.Error("Verify rejected the hash of an empty password")
	}
	if hasher.Verify("x", encoded) {
		t.Error("Verify accepted a non-empty password for the empty-password hash")
	}
}
