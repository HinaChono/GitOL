// Package auth implements GitOL's single-admin authentication, PAT, session
// and rate-limiting primitives.
package auth

import (
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	// Argon2id parameters: 64 MiB memory, 2 iterations, 1 lane, 32-byte key.
	argonMemory  = 64 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	SaltLen      = 16

	MinPasswordLen = 12
	MaxPasswordLen = 256
)

var (
	ErrPasswordPolicy     = errors.New("password must be 12-256 characters")
	ErrNotInitialized     = errors.New("admin account is not initialized")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrTokenNotFound      = errors.New("token not found")
	ErrInvalidToken       = errors.New("invalid token")
)

// Scope is a personal access token permission.
type Scope string

const (
	ScopeRead  Scope = "repo:read"
	ScopeWrite Scope = "repo:write"
)

// Token is the persisted metadata of a personal access token (no raw secret).
type Token struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Scopes     []Scope `json:"scopes"`
	Hash       string  `json:"hash"` // SHA-512(secret), 128 hex chars
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
}

func cloneToken(t Token) Token {
	out := t
	out.Scopes = append([]Scope(nil), t.Scopes...)
	return out
}

// ValidatePassword enforces the length policy (12-256 Unicode code points,
// no forced complexity rules).
func ValidatePassword(pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < MinPasswordLen || n > MaxPasswordLen {
		return fmt.Errorf("%w (got %d characters)", ErrPasswordPolicy, n)
	}
	return nil
}

// HashPassword derives an Argon2id password hash string.
func HashPassword(pw string) (string, error) {
	if err := ValidatePassword(pw); err != nil {
		return "", err
	}
	salt := make([]byte, SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMemory, argonTime, argonThreads,
		enc.EncodeToString(salt), enc.EncodeToString(sum)), nil
}

// VerifyPassword checks a password against an encoded hash. A mismatch
// returns (false, nil); a malformed hash returns an error.
func VerifyPassword(encoded, pw string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" {
		return false, errors.New("malformed password hash")
	}
	var mem uint32
	var tim uint32
	var par uint8
	for _, kv := range strings.Split(parts[2], ",") {
		pair := strings.SplitN(kv, "=", 2)
		if len(pair) != 2 {
			return false, errors.New("malformed argon2 params")
		}
		v, err := strconv.ParseUint(pair[1], 10, 32)
		if err != nil {
			return false, errors.New("malformed argon2 params")
		}
		switch pair[0] {
		case "m":
			mem = uint32(v)
		case "t":
			tim = uint32(v)
		case "p":
			if v == 0 || v > 255 {
				return false, errors.New("malformed argon2 params")
			}
			par = uint8(v)
		}
	}
	if mem == 0 || tim == 0 || par == 0 {
		return false, errors.New("malformed argon2 params")
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[3])
	if err != nil {
		return false, errors.New("malformed salt")
	}
	want, err := enc.DecodeString(parts[4])
	if err != nil {
		return false, errors.New("malformed hash")
	}
	//nolint:gosec // len(want) is the decoded Argon2 hash length (32 bytes), bounded below 1 KiB.
	got := argon2.IDKey([]byte(pw), salt, tim, mem, par, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// TokenSecretHash returns the SHA-512 hex digest used to store PAT secrets.
func TokenSecretHash(secret string) string {
	sum := sha512.Sum512([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// GenerateSecret returns n random bytes encoded as base64url (no padding).
func GenerateSecret(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// GenerateHex returns n random bytes as lowercase hex.
func GenerateHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Principal is the authenticated caller (admin session or PAT).
type Principal struct {
	Admin     bool
	Via       string // "session" or "pat"
	SessionID string
	CSRF      string
	TokenID   string
	Label     string
	Scopes    map[Scope]bool
}

// HasScope reports whether a principal may perform a repo operation with scope.
// Admin sessions have all scopes; repo:write implies repo:read.
func (p *Principal) HasScope(scope Scope) bool {
	if p == nil {
		return false
	}
	if p.Admin {
		return true
	}
	if p.Scopes[ScopeWrite] {
		return true
	}
	return p.Scopes[scope]
}

// IsAdmin reports whether the principal is an authenticated admin session.
func (p *Principal) IsAdmin() bool { return p != nil && p.Admin }
