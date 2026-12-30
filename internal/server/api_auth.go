package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/HinaChono/GitOL/internal/server/auth"
)

type loginRequest struct {
	Password string `json:"password"`
}

type tokenView struct {
	ID         string       `json:"id"`
	Label      string       `json:"label"`
	Scopes     []auth.Scope `json:"scopes"`
	CreatedAt  string       `json:"created_at"`
	LastUsedAt *string      `json:"last_used_at,omitempty"`
}

func toTokenView(t auth.Token) tokenView {
	return tokenView{ID: t.ID, Label: t.Label, Scopes: t.Scopes, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt}
}

func retryAfterSeconds(d time.Duration) int {
	s := int((d + time.Second - 1) / time.Second)
	if s < 1 {
		s = 1
	}
	return s
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !a.originAllowed(r.Header.Get("Origin")) {
		writeAPIError(w, http.StatusForbidden, "origin_forbidden", "request origin is not allowed")
		return
	}
	ip := remoteIP(r)
	if ok, retry := a.ipLimiter.Allow(ip); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retry)))
		writeAPIError(w, http.StatusTooManyRequests, "rate_limited", "too many failed login attempts; try again later")
		return
	}
	if ok, retry := a.glLimiter.Allow("global"); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retry)))
		writeAPIError(w, http.StatusTooManyRequests, "rate_limited", "too many failed login attempts; try again later")
		return
	}
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Password == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "password is required")
		return
	}
	if err := a.authStore.VerifyPassword(req.Password); err != nil {
		a.ipLimiter.RecordFailure(ip)
		a.glLimiter.RecordFailure("global")
		writeAPIError(w, http.StatusUnauthorized, "invalid_credentials", "invalid password")
		return
	}
	a.ipLimiter.RecordSuccess(ip)
	a.glLimiter.RecordSuccess("global")
	sess, err := a.sessions.Create()
	if err != nil {
		a.log.Error("create session failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "could not create session")
		return
	}
	a.setSessionCookie(w, r, sess.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]string{"name": "admin", "role": "admin"}, "csrf_token": sess.CSRF,
	})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, ok := a.apiAuth(w, r, false, "")
	if !ok {
		return
	}
	if p.Via == "session" {
		a.sessions.Delete(p.SessionID)
	}
	a.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	p, ok := a.apiAuth(w, r, true, "")
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]string{"name": "admin", "role": "admin"}, "csrf_token": p.CSRF,
	})
}

type passwordChangeRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (a *App) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	var req passwordChangeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := auth.ValidatePassword(req.NewPassword); err != nil {
		writeAPIError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	if err := a.authStore.VerifyPassword(req.CurrentPassword); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_current_password", "current password is incorrect")
		return
	}
	if err := a.authStore.SetPassword(req.NewPassword); err != nil {
		a.writeServiceError(w, err)
		return
	}
	a.sessions.DeleteAll()
	a.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleListTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	tokens := a.authStore.ListTokens()
	items := make([]tokenView, 0, len(tokens))
	for _, t := range tokens {
		items = append(items, toTokenView(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type tokenCreateRequest struct {
	Label  string       `json:"label"`
	Scopes []auth.Scope `json:"scopes"`
}

func (a *App) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	var req tokenCreateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	tok, secret, err := a.authStore.CreateToken(req.Label, req.Scopes)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": toTokenView(tok), "secret": secret})
}

func (a *App) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	id := r.PathValue("id")
	if err := a.authStore.RevokeToken(id); err != nil {
		if errors.Is(err, auth.ErrTokenNotFound) {
			writeAPIError(w, http.StatusNotFound, "token_not_found", "token not found")
		} else {
			a.writeServiceError(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
