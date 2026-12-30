package auth

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPasswordHashAndVerify(t *testing.T) {
	if err := ValidatePassword("short"); !errors.Is(err, ErrPasswordPolicy) {
		t.Fatalf("short password err = %v, want ErrPasswordPolicy", err)
	}
	if err := ValidatePassword("correct-horse-battery-staple"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	hash, err := HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "argon2id$v=19$m=65536,t=2,p=1$") {
		t.Fatalf("unexpected hash format: %q", hash)
	}
	if strings.Contains(hash, "correct-horse") {
		t.Fatal("hash contains plaintext")
	}
	ok, err := VerifyPassword(hash, "correct-horse-battery-staple")
	if err != nil || !ok {
		t.Fatalf("verify correct = %v, %v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong-password-123")
	if err != nil || ok {
		t.Fatalf("verify wrong = %v, %v", ok, err)
	}
	hash2, _ := HashPassword("correct-horse-battery-staple")
	if hash == hash2 {
		t.Fatal("hashes must use unique salts")
	}
}

func TestStoreTokensUseSHA512AndScopes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	store, err := InitStore(path, "correct-horse-battery-staple", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("auth.json mode = %v", info.Mode().Perm())
	}
	tok, secret, err := store.CreateToken("laptop", []Scope{ScopeRead, ScopeWrite})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, "gitol_pat_"+tok.ID+"_") {
		t.Fatalf("token format = %q", secret)
	}
	rawSecret := strings.TrimPrefix(secret, "gitol_pat_"+tok.ID+"_")
	if len(rawSecret) < 40 {
		t.Fatalf("secret too short: %d", len(rawSecret))
	}
	if len(tok.Hash) != 128 {
		t.Fatalf("token hash length = %d, want 128 (sha512 hex)", len(tok.Hash))
	}
	if _, err := hex.DecodeString(tok.Hash); err != nil {
		t.Fatalf("token hash not hex: %v", err)
	}
	if tok.Hash == rawSecret {
		t.Fatal("token hash must not equal secret")
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), rawSecret) {
		t.Fatal("auth.json must not contain raw PAT secret")
	}
	p, err := store.ValidatePAT(secret)
	if err != nil {
		t.Fatalf("ValidatePAT: %v", err)
	}
	if !p.HasScope(ScopeRead) || !p.HasScope(ScopeWrite) || p.TokenID != tok.ID {
		t.Fatalf("unexpected principal: %+v", p)
	}
	if _, err := store.ValidatePAT(secret + "x"); err == nil {
		t.Fatal("modified token must fail")
	}
	// read-only token
	ro, roSecret, _ := store.CreateToken("ci", []Scope{ScopeRead})
	rp, err := store.ValidatePAT(roSecret)
	if err != nil {
		t.Fatal(err)
	}
	if !rp.HasScope(ScopeRead) || rp.HasScope(ScopeWrite) {
		t.Fatalf("read-only token scopes wrong: %+v", rp.Scopes)
	}
	if err := store.RevokeToken(ro.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ValidatePAT(roSecret); err == nil {
		t.Fatal("revoked token must fail")
	}
	tokens := store.ListTokens()
	if len(tokens) != 1 || tokens[0].ID != tok.ID {
		t.Fatalf("list tokens = %+v", tokens)
	}
	// Reopen from disk and make sure token persists and last-used updated.
	now = now.Add(2 * time.Minute)
	store2, err := OpenStore(path, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store2.ValidatePAT(secret); err != nil {
		t.Fatalf("reopened ValidatePAT: %v", err)
	}
	if err := store2.VerifyPassword("correct-horse-battery-staple"); err != nil {
		t.Fatalf("reopened password verify: %v", err)
	}
	if err := store2.ChangePassword("correct-horse-battery-staple", "another-very-long-password-2"); err != nil {
		t.Fatal(err)
	}
	if err := store2.VerifyPassword("another-very-long-password-2"); err != nil {
		t.Fatal(err)
	}
	if err := store2.ResetOffline("final-long-password-999"); err != nil {
		t.Fatal(err)
	}
	if len(store2.ListTokens()) != 0 {
		t.Fatal("offline reset must revoke tokens")
	}
	if err := store2.VerifyPassword("final-long-password-999"); err != nil {
		t.Fatal(err)
	}
}

func TestOpenMissingStoreFails(t *testing.T) {
	if _, err := OpenStore(filepath.Join(t.TempDir(), "auth.json"), time.Now); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("err = %v, want ErrNotInitialized", err)
	}
}

func TestSessionManagerExpiryAndDeleteAll(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	m := NewSessionManager(10*time.Minute, 30*time.Minute, func() time.Time { return now })
	s1, err := m.Create()
	if err != nil {
		t.Fatal(err)
	}
	if s1.ID == "" || s1.CSRF == "" || s1.ID == s1.CSRF {
		t.Fatalf("bad session: %+v", s1)
	}
	if _, ok := m.Get(s1.ID); !ok {
		t.Fatal("session should exist")
	}
	now = now.Add(11 * time.Minute)
	if _, ok := m.Get(s1.ID); ok {
		t.Fatal("idle session should expire")
	}
	s2, _ := m.Create()
	now = now.Add(5 * time.Minute)
	if _, ok := m.Get(s2.ID); !ok {
		t.Fatal("active session lost")
	}
	// absolute expiry
	now = now.Add(26 * time.Minute)
	if _, ok := m.Get(s2.ID); ok {
		t.Fatal("absolute expiry should apply")
	}
	s3, _ := m.Create()
	m.DeleteAll()
	if _, ok := m.Get(s3.ID); ok {
		t.Fatal("DeleteAll did not clear sessions")
	}
}

func TestRateLimiterBackoff(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(3, 10*time.Minute, 30*time.Second, 2*time.Minute, func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if ok, _ := rl.Allow("1.2.3.4"); !ok {
			t.Fatalf("attempt %d should be allowed", i)
		}
		rl.RecordFailure("1.2.3.4")
	}
	ok, retry := rl.Allow("1.2.3.4")
	if ok || retry != 30*time.Second {
		t.Fatalf("after 3 failures Allow = %v, %v", ok, retry)
	}
	now = now.Add(31 * time.Second)
	if ok, _ := rl.Allow("1.2.3.4"); !ok {
		t.Fatal("should be allowed after lockout")
	}
	for i := 0; i < 3; i++ {
		rl.RecordFailure("1.2.3.4")
	}
	ok, retry = rl.Allow("1.2.3.4")
	if ok || retry > 60*time.Second || retry <= 0 {
		t.Fatalf("expected escalated lockout, got ok=%v retry=%v", ok, retry)
	}
	if ok, _ := rl.Allow("5.6.7.8"); !ok {
		t.Fatal("other key must not be limited")
	}
	rl.RecordSuccess("1.2.3.4")
	now = now.Add(3 * time.Minute)
	if ok, _ := rl.Allow("1.2.3.4"); !ok {
		t.Fatal("success should reset limiter")
	}
}
