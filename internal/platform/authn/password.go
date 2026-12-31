package authn

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory      = 65536
	argonIterations  = 3
	argonParallelism = 2
	argonSaltLength  = 16
	argonKeyLength   = 32
)

type PasswordHasher struct {
	rand io.Reader
}

func NewPasswordHasher() *PasswordHasher {
	return &PasswordHasher{rand: rand.Reader}
}

func (h *PasswordHasher) Hash(password string) (string, error) {
	reader := h.rand
	if reader == nil {
		reader = rand.Reader
	}

	salt := make([]byte, argonSaltLength)
	if _, err := io.ReadFull(reader, salt); err != nil {
		return "", fmt.Errorf("authn: generate salt: %w", err)
	}

	key := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, argonKeyLength)
	encode := base64.RawStdEncoding
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonIterations,
		argonParallelism,
		encode.EncodeToString(salt),
		encode.EncodeToString(key),
	), nil
}

func (h *PasswordHasher) Verify(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false
	}
	if parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return false
	}

	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return false
	}
	memoryRaw, ok := parseParam(params[0], "m")
	if !ok {
		return false
	}
	iterationsRaw, ok := parseParam(params[1], "t")
	if !ok {
		return false
	}
	parallelismRaw, ok := parseParam(params[2], "p")
	if !ok {
		return false
	}

	memory, err := strconv.ParseUint(memoryRaw, 10, 32)
	if err != nil || memory == 0 || memory > 1<<20 {
		return false
	}
	iterations, err := strconv.ParseUint(iterationsRaw, 10, 32)
	if err != nil || iterations == 0 || iterations > 100 {
		return false
	}
	parallelism, err := strconv.ParseUint(parallelismRaw, 10, 8)
	if err != nil || parallelism == 0 {
		return false
	}

	encode := base64.RawStdEncoding
	salt, err := encode.DecodeString(parts[4])
	if err != nil || len(salt) == 0 || len(salt) > 64 {
		return false
	}
	hash, err := encode.DecodeString(parts[5])
	if err != nil || len(hash) < 8 || len(hash) > 128 {
		return false
	}

	key := argon2.IDKey(
		[]byte(password),
		salt,
		uint32(iterations),
		uint32(memory),
		uint8(parallelism),
		uint32(len(hash)),
	)
	return subtle.ConstantTimeCompare(key, hash) == 1
}

func parseParam(value, name string) (string, bool) {
	prefix := name + "="
	if !strings.HasPrefix(value, prefix) {
		return "", false
	}
	return strings.TrimPrefix(value, prefix), true
}
