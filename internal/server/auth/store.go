package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type authData struct {
	Version      int     `json:"version"`
	PasswordHash string  `json:"password_hash"`
	Tokens       []Token `json:"tokens"`
}

// Store persists the admin password hash and PAT metadata in auth.json.
type Store struct {
	mu   sync.Mutex
	path string
	data authData
	now  func() time.Time
	// lastPersist tracks when each PAT's last_used_at was last written to disk,
	// throttling auth.json rewrites during bursts of Git HTTP requests.
	lastPersist map[string]time.Time
}

// InitStore creates a new auth.json with the given admin password.
func InitStore(path, password string, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	s := &Store{path: path, now: now, data: authData{Version: 1, PasswordHash: hash, Tokens: []Token{}}, lastPersist: map[string]time.Time{}}
	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// OpenStore loads an existing auth.json.
func OpenStore(path string, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotInitialized
		}
		return nil, err
	}
	var data authData
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, fmt.Errorf("parse auth store: %w", err)
	}
	if data.Version == 0 {
		data.Version = 1
	}
	if data.Tokens == nil {
		data.Tokens = []Token{}
	}
	if data.PasswordHash == "" {
		return nil, ErrNotInitialized
	}
	return &Store{path: path, data: data, now: now, lastPersist: map[string]time.Time{}}, nil
}

// Path returns the auth store path.
func (s *Store) Path() string { return s.path }

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic0600(s.path, append(b, '\n'))
}

func writeFileAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gitol-auth-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// VerifyPassword checks the admin password. Returns ErrInvalidCredentials on mismatch.
func (s *Store) VerifyPassword(pw string) error {
	s.mu.Lock()
	hash := s.data.PasswordHash
	s.mu.Unlock()
	if hash == "" {
		return ErrNotInitialized
	}
	ok, err := VerifyPassword(hash, pw)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidCredentials
	}
	return nil
}

// SetPassword validates and stores a new password hash.
func (s *Store) SetPassword(pw string) error {
	hash, err := HashPassword(pw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.PasswordHash = hash
	return s.saveLocked()
}

// ChangePassword verifies the current password and sets a new one.
func (s *Store) ChangePassword(current, next string) error {
	if err := s.VerifyPassword(current); err != nil {
		return err
	}
	return s.SetPassword(next)
}

// ResetOffline sets a new password hash and clears all PAT metadata (CLI use).
func (s *Store) ResetOffline(next string) error {
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.PasswordHash = hash
	s.data.Tokens = []Token{}
	s.lastPersist = map[string]time.Time{}
	return s.saveLocked()
}

// CreateToken issues a new PAT. The plaintext secret is returned exactly once.
func (s *Store) CreateToken(label string, scopes []Scope) (Token, string, error) {
	label = strings.TrimSpace(label)
	if label == "" || len(label) > 100 {
		return Token{}, "", errors.New("token label must be 1-100 characters")
	}
	norm, err := normalizeScopes(scopes)
	if err != nil {
		return Token{}, "", err
	}
	id, err := GenerateHex(8)
	if err != nil {
		return Token{}, "", err
	}
	secret, err := GenerateSecret(32)
	if err != nil {
		return Token{}, "", err
	}
	now := s.now().UTC().Format(time.RFC3339)
	tok := Token{ID: id, Label: label, Scopes: norm, Hash: TokenSecretHash(secret), CreatedAt: now}
	full := "gitol_pat_" + id + "_" + secret
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Tokens = append(s.data.Tokens, tok)
	if err := s.saveLocked(); err != nil {
		s.data.Tokens = s.data.Tokens[:len(s.data.Tokens)-1]
		return Token{}, "", err
	}
	return cloneToken(tok), full, nil
}

func normalizeScopes(scopes []Scope) ([]Scope, error) {
	if len(scopes) == 0 {
		return nil, errors.New("at least one scope is required (repo:read or repo:write)")
	}
	seen := map[Scope]bool{}
	out := make([]Scope, 0, len(scopes))
	for _, sc := range scopes {
		if sc != ScopeRead && sc != ScopeWrite {
			return nil, fmt.Errorf("unsupported scope %q", sc)
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out, nil
}

// ListTokens returns copies of all tokens (metadata only).
func (s *Store) ListTokens() []Token {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Token, 0, len(s.data.Tokens))
	for _, t := range s.data.Tokens {
		out = append(out, cloneToken(t))
	}
	return out
}

// RevokeToken deletes a token by ID.
func (s *Store) RevokeToken(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.data.Tokens {
		if t.ID == id {
			s.data.Tokens = append(s.data.Tokens[:i], s.data.Tokens[i+1:]...)
			delete(s.lastPersist, id)
			return s.saveLocked()
		}
	}
	return ErrTokenNotFound
}

// ClearTokens revokes all PATs.
func (s *Store) ClearTokens() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Tokens = []Token{}
	s.lastPersist = map[string]time.Time{}
	return s.saveLocked()
}

var dummyHash = TokenSecretHash("gitol-dummy-secret-for-constant-time")

// ValidatePAT validates a full PAT string and returns the PAT principal.
func (s *Store) ValidatePAT(full string) (*Principal, error) {
	secret, id, ok := parsePAT(full)
	if !ok {
		// burn comparable work to avoid trivial timing differences
		_ = TokenSecretHash(full)
		return nil, ErrInvalidToken
	}
	gotHash := TokenSecretHash(secret)
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.data.Tokens {
		if s.data.Tokens[i].ID == id {
			idx = i
			break
		}
	}
	wantHash := dummyHash
	if idx >= 0 {
		wantHash = s.data.Tokens[idx].Hash
	}
	if subtleEqualHex(gotHash, wantHash) == 0 || idx < 0 {
		return nil, ErrInvalidToken
	}
	nowTime := s.now().UTC()
	now := nowTime.Format(time.RFC3339)
	s.data.Tokens[idx].LastUsedAt = &now
	// Persist last_used_at at most once per minute per token; the in-memory
	// value stays fresh for listings while avoiding an fsync+rename per request.
	if prev, ok := s.lastPersist[s.data.Tokens[idx].ID]; !ok || nowTime.Sub(prev) >= time.Minute {
		s.lastPersist[s.data.Tokens[idx].ID] = nowTime
		_ = s.saveLocked()
	}
	tok := cloneToken(s.data.Tokens[idx])
	scopes := make(map[Scope]bool, len(tok.Scopes))
	for _, sc := range tok.Scopes {
		scopes[sc] = true
	}
	return &Principal{Via: "pat", TokenID: tok.ID, Label: tok.Label, Scopes: scopes}, nil
}

func parsePAT(full string) (secret, id string, ok bool) {
	const prefix = "gitol_pat_"
	if !strings.HasPrefix(full, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(full, prefix)
	parts := strings.SplitN(rest, "_", 2)
	if len(parts) != 2 || len(parts[0]) != 16 || parts[1] == "" {
		return "", "", false
	}
	for _, c := range parts[0] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", "", false
		}
	}
	return parts[1], parts[0], true
}

func subtleEqualHex(a, b string) int {
	if len(a) != len(b) {
		return 0
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	if v == 0 {
		return 1
	}
	return 0
}
