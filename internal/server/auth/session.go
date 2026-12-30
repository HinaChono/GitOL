package auth

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

// Session is an in-memory admin browser session.
type Session struct {
	ID           string
	CSRF         string
	CreatedAt    time.Time
	LastSeen     time.Time
	ExpiresAt    time.Time
	AbsoluteExit time.Time
}

// SessionManager stores admin sessions in memory (lost on restart by design).
type SessionManager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	idle     time.Duration
	absolute time.Duration
	now      func() time.Time
}

func NewSessionManager(idle, absolute time.Duration, now func() time.Time) *SessionManager {
	if now == nil {
		now = time.Now
	}
	if idle <= 0 {
		idle = 7 * 24 * time.Hour
	}
	if absolute <= 0 {
		absolute = 30 * 24 * time.Hour
	}
	return &SessionManager{sessions: map[string]*Session{}, idle: idle, absolute: absolute, now: now}
}

func randomToken32() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Create issues a new session with random ID and CSRF token.
func (m *SessionManager) Create() (Session, error) {
	id, err := randomToken32()
	if err != nil {
		return Session{}, err
	}
	csrf, err := randomToken32()
	if err != nil {
		return Session{}, err
	}
	now := m.now()
	s := &Session{ID: id, CSRF: csrf, CreatedAt: now, LastSeen: now, ExpiresAt: now.Add(m.idle), AbsoluteExit: now.Add(m.absolute)}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return *s, nil
}

// Get returns a valid session and refreshes its idle timer.
func (m *SessionManager) Get(id string) (Session, bool) {
	if id == "" {
		return Session{}, false
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return Session{}, false
	}
	if now.After(s.ExpiresAt) || now.After(s.AbsoluteExit) {
		delete(m.sessions, id)
		return Session{}, false
	}
	s.LastSeen = now
	s.ExpiresAt = now.Add(m.idle)
	if s.ExpiresAt.After(s.AbsoluteExit) {
		s.ExpiresAt = s.AbsoluteExit
	}
	return *s, true
}

// Delete removes a session.
func (m *SessionManager) Delete(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

// DeleteAll removes all sessions (password change / logout all).
func (m *SessionManager) DeleteAll() {
	m.mu.Lock()
	m.sessions = map[string]*Session{}
	m.mu.Unlock()
}

// Count returns the number of sessions (including expired entries not yet pruned).
func (m *SessionManager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
