package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

type apiErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func writeAPIError(w http.ResponseWriter, status int, code, message string, details ...any) {
	var d any
	if len(details) > 0 {
		d = details[0]
	}
	writeJSON(w, status, map[string]apiErrorDetail{"error": {Code: code, Message: message, Details: d}})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "invalid JSON request body")
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must contain a single JSON value")
		return false
	}
	return true
}

func normalizeOrigin(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", false
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), true
}

func (a *App) allowedOrigins() []string {
	pub, _ := normalizeOrigin(a.cfg.Server.PublicURL)
	out := []string{pub}
	for _, o := range a.cfg.Server.AllowedOrigins {
		if n, ok := normalizeOrigin(o); ok {
			out = append(out, n)
		}
	}
	return out
}

// originAllowed checks a browser Origin header against public_url + allowed_origins.
// An absent Origin header is allowed (non-browser clients).
func (a *App) originAllowed(origin string) bool {
	if origin == "" {
		return true
	}
	norm, ok := normalizeOrigin(origin)
	if !ok {
		return false
	}
	for _, allowed := range a.allowedOrigins() {
		if norm == allowed {
			return true
		}
	}
	return false
}

func (a *App) resolvePrincipal(r *http.Request) (*auth.Principal, error) {
	if c, err := r.Cookie("gitol_session"); err == nil && c.Value != "" {
		if sess, ok := a.sessions.Get(c.Value); ok {
			return &auth.Principal{Admin: true, Via: "session", SessionID: sess.ID, CSRF: sess.CSRF}, nil
		}
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		if tok != "" {
			if p, err := a.authStore.ValidatePAT(tok); err == nil {
				return p, nil
			}
		}
	}
	return nil, auth.ErrInvalidCredentials
}

// apiAuth authenticates and authorizes an API request, enforcing CSRF/Origin
// for cookie-session mutations. It writes the error response on failure.
func (a *App) apiAuth(w http.ResponseWriter, r *http.Request, adminOnly bool, scope auth.Scope) (*auth.Principal, bool) {
	p, err := a.resolvePrincipal(r)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return nil, false
	}
	if adminOnly && !p.Admin {
		writeAPIError(w, http.StatusForbidden, "admin_required", "administrator session required")
		return nil, false
	}
	if scope != "" && !p.HasScope(scope) {
		writeAPIError(w, http.StatusForbidden, "insufficient_scope", "token lacks required scope")
		return nil, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && p.Via == "session" {
		if r.Header.Get("X-GitOL-CSRF") != p.CSRF {
			writeAPIError(w, http.StatusForbidden, "csrf_failed", "missing or invalid CSRF token")
			return nil, false
		}
		if !a.originAllowed(r.Header.Get("Origin")) {
			writeAPIError(w, http.StatusForbidden, "origin_forbidden", "request origin is not allowed")
			return nil, false
		}
	}
	return p, true
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (a *App) requestIsSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.HasPrefix(strings.ToLower(a.cfg.Server.PublicURL), "https://")
}

const sessionCookieName = "gitol_session"

func (a *App) setSessionCookie(w http.ResponseWriter, r *http.Request, sessionID string) {
	//nolint:gosec // HttpOnly and SameSite are always set; Secure is dynamic (TLS or https public_url).
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: sessionID, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: a.requestIsSecure(r), MaxAge: 30 * 24 * 60 * 60,
	})
}

func (a *App) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	//nolint:gosec // HttpOnly and SameSite are always set; Secure is dynamic (TLS or https public_url).
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.requestIsSecure(r), MaxAge: -1})
}

// writeServiceError maps domain errors to HTTP error codes/messages.
func (a *App) writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, ErrRepoNotFound), errors.Is(err, txn.ErrRepoNotFound):
		writeAPIError(w, http.StatusNotFound, "repo_not_found", "repository not found")
	case errors.Is(err, ErrRepoAmbiguous):
		writeAPIError(w, http.StatusConflict, "repo_ambiguous", "multiple storage connections expose this owner/name")
	case errors.Is(err, txn.ErrRepoExists):
		writeAPIError(w, http.StatusConflict, "repo_exists", "repository already exists")
	case errors.Is(err, ErrStorageIncomplete):
		writeAPIError(w, http.StatusConflict, "storage_incomplete", "storage root has an incomplete .gitol directory; inspect or remove it manually")
	case errors.Is(err, ErrStorageInvalid):
		writeAPIError(w, http.StatusConflict, "storage_invalid", "storage manifest is invalid or unreadable")
	case errors.Is(err, txn.ErrRepoIncomplete):
		writeAPIError(w, http.StatusConflict, "repo_incomplete", "repository has incomplete creation residue; clean it explicitly before creating again")
	case errors.Is(err, txn.ErrRepoCorrupt):
		writeAPIError(w, http.StatusConflict, "repo_corrupt", "repository data is invalid; inspect and clean it explicitly")
	case errors.Is(err, ErrStorageDuplicateRoot):
		writeAPIError(w, http.StatusConflict, "storage_root_exists", "another storage connection already points to this storage root")
	case errors.Is(err, ErrStorageFormatUnsupported), errors.Is(err, format.ErrUnsupportedFormatVersion):
		writeAPIError(w, http.StatusConflict, "unsupported_format_version", "storage format is newer than this GitOL version")
	case errors.Is(err, ErrStorageAlreadyInitialized):
		writeAPIError(w, http.StatusConflict, "storage_already_initialized", "storage root is already initialized; use attach mode")
	case errors.Is(err, ErrStorageIDExists):
		writeAPIError(w, http.StatusConflict, "storage_id_exists", "storage connection id already exists")
	case errors.Is(err, ErrStorageNotFound):
		writeAPIError(w, http.StatusNotFound, "storage_not_found", "storage connection not found")
	case errors.Is(err, ErrStorageHasRepos):
		writeAPIError(w, http.StatusConflict, "storage_has_repositories", "storage connection still has repositories; delete repositories first")
	case errors.Is(err, ErrStorageNotWritable):
		writeAPIError(w, http.StatusConflict, "storage_not_writable", "storage capabilities are limited; set coordination=\"single-writer\" explicitly if only one instance writes")
	case errors.Is(err, ErrStorageUnauthorized), errors.Is(err, storage.ErrUnauthorized):
		writeAPIError(w, http.StatusBadGateway, "storage_unauthorized", "storage authentication failed")
	case errors.Is(err, ErrStorageUnavailable), errors.Is(err, storage.ErrTransient):
		writeAPIError(w, http.StatusServiceUnavailable, "storage_unavailable", "storage is unavailable")
	case errors.Is(err, ErrStorageConfigInvalid):
		writeAPIError(w, http.StatusBadRequest, "invalid_storage_config", err.Error())
	case errors.Is(err, ErrRepoNameConflict):
		writeAPIError(w, http.StatusConflict, "repo_exists", err.Error())
	case errors.Is(err, ErrStorageAlreadyConnected):
		writeAPIError(w, http.StatusConflict, "connection_exists", err.Error())
	case errors.Is(err, ErrConnectionNotFound):
		writeAPIError(w, http.StatusNotFound, "connection_not_found", err.Error())
	case errors.Is(err, ErrLastConnection):
		writeAPIError(w, http.StatusConflict, "last_connection", err.Error())
	case errors.Is(err, ErrStorageConfigInvalid):
		writeAPIError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, txn.ErrRepoBusy):
		writeAPIError(w, http.StatusConflict, "repo_busy", "repository is busy, retry")
	case errors.Is(err, txn.ErrLeaseLost), errors.Is(err, txn.ErrConflict):
		writeAPIError(w, http.StatusConflict, "conflict", "concurrent state change, retry")
	case errors.Is(err, txn.ErrDefaultBranch):
		writeAPIError(w, http.StatusConflict, "default_branch_protected", "the default branch cannot be deleted")
	case errors.Is(err, txn.ErrRefNotFound):
		writeAPIError(w, http.StatusNotFound, "ref_not_found", "ref not found")
	case errors.Is(err, txn.ErrSnapshotNotFound):
		writeAPIError(w, http.StatusNotFound, "snapshot_not_found", "snapshot not found")
	case errors.Is(err, txn.ErrSnapshotNotRetained):
		writeAPIError(w, http.StatusGone, "snapshot_not_retained", "snapshot is no longer retained")
	default:
		a.log.Warn("api internal error", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}

func encodeOffsetCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

func decodeOffsetCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(string(b))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid cursor")
	}
	return n, nil
}

func parsePositiveInt(q string, def, max int) (int, error) {
	if q == "" {
		return def, nil
	}
	n, err := strconv.Atoi(q)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("must be a positive integer")
	}
	if max > 0 && n > max {
		n = max
	}
	return n, nil
}

func nowRFC3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }
