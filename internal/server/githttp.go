package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

var protocolHeaderRe = regexp.MustCompile(`^[A-Za-z0-9=:.,_-]{1,128}$`)

func (a *App) protocolEnv(r *http.Request) []string {
	v := strings.TrimSpace(r.Header.Get("Git-Protocol"))
	if v == "" || !protocolHeaderRe.MatchString(v) {
		return nil
	}
	return []string{"GIT_PROTOCOL=" + v}
}

func gitAuthError(w http.ResponseWriter, status int, msg string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="GitOL"`)
	}
	http.Error(w, msg, status)
}

// authenticateGit validates HTTP Basic PAT credentials and scope.
func (a *App) authenticateGit(r *http.Request, writeScope bool) (*auth.Principal, int, string) {
	_, pass, ok := r.BasicAuth()
	if !ok || pass == "" {
		return nil, http.StatusUnauthorized, "authentication required"
	}
	p, err := a.authStore.ValidatePAT(pass)
	if err != nil {
		return nil, http.StatusUnauthorized, "invalid credentials"
	}
	need := auth.ScopeRead
	if writeScope {
		need = auth.ScopeWrite
	}
	if !p.HasScope(need) {
		return nil, http.StatusForbidden, "insufficient token scope"
	}
	return p, 0, ""
}

func (a *App) resolveGitRepo(w http.ResponseWriter, r *http.Request) (*LocalRepoMeta, bool) {
	owner := r.PathValue("owner")
	name := strings.TrimSuffix(r.PathValue("repo"), ".git")
	if name == "" {
		http.Error(w, "repository not found", http.StatusNotFound)
		return nil, false
	}
	meta, err := a.repos.Resolve(r.Context(), owner, name)
	if err != nil {
		switch {
		case errors.Is(err, ErrRepoAmbiguous):
			http.Error(w, "ambiguous repository name", http.StatusConflict)
		default:
			http.Error(w, "repository not found", http.StatusNotFound)
		}
		return nil, false
	}
	return meta, true
}

func gitCloudStatus(err error) (int, string) {
	switch {
	case errors.Is(err, txn.ErrRepoNotFound), errors.Is(err, ErrRepoNotFound):
		return http.StatusNotFound, "repository not found"
	case errors.Is(err, txn.ErrRepoCorrupt), errors.Is(err, txn.ErrRepoIncomplete):
		return http.StatusConflict, "repository is corrupt or incomplete"
	case errors.Is(err, format.ErrUnsupportedFormatVersion), errors.Is(err, ErrStorageFormatUnsupported):
		return http.StatusConflict, "unsupported storage format version"
	case errors.Is(err, txn.ErrRepoBusy):
		return http.StatusServiceUnavailable, "repository is busy, retry"
	case errors.Is(err, ErrStorageNotWritable):
		return http.StatusServiceUnavailable, "storage is not writable"
	case errors.Is(err, ErrStorageUnavailable), errors.Is(err, storage.ErrTransient):
		return http.StatusServiceUnavailable, "storage is unavailable"
	case errors.Is(err, ErrStorageUnauthorized), errors.Is(err, storage.ErrUnauthorized):
		return http.StatusBadGateway, "storage authentication failed"
	case errors.Is(err, storage.ErrPreconditionFailed):
		return http.StatusConflict, "cloud state conflict"
	default:
		return http.StatusInternalServerError, "git operation failed"
	}
}

func serviceAdvertisementPrefix(service string) []byte {
	line := fmt.Sprintf("# service=%s\n", service)
	return []byte(fmt.Sprintf("%04x%s0000", len(line)+4, line))
}

const maxFetchRequestBytes = 16 << 20

var errRequestBodyTooLarge = errors.New("request body too large")

// countingLimitReader bounds the number of decompressed bytes read from the
// underlying reader and flags the shared exceeded bit when the limit is crossed.
type countingLimitReader struct {
	r        io.Reader
	max      int64
	read     int64
	exceeded *atomic.Bool
}

func (c *countingLimitReader) Read(p []byte) (int, error) {
	remaining := c.max - c.read
	if remaining < 0 {
		remaining = 0
	}
	buf := p
	if int64(len(buf)) > remaining+1 {
		buf = buf[:remaining+1]
	}
	n, err := c.r.Read(buf)
	if n > 0 {
		c.read += int64(n)
		if c.read > c.max {
			c.exceeded.Store(true)
			allowed := int(remaining)
			if allowed > n {
				allowed = n
			}
			return allowed, errRequestBodyTooLarge
		}
	}
	return n, err
}

func openRequestBodyLimited(r *http.Request, w http.ResponseWriter, max int64) (io.Reader, *atomic.Bool, func(), error) {
	exceeded := &atomic.Bool{}
	if max > 0 && r.ContentLength > max {
		return nil, exceeded, func() {}, errRequestBodyTooLarge
	}
	body := r.Body
	if max > 0 && w != nil {
		body = http.MaxBytesReader(w, body, max)
	}
	tracked := &exceededReader{r: body, exceeded: exceeded}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))) {
	case "", "identity":
		return tracked, exceeded, func() {}, nil
	case "gzip":
		gz, err := gzip.NewReader(tracked)
		if err != nil {
			return nil, exceeded, func() {}, err
		}
		var limited io.Reader = gz
		if max > 0 {
			limited = &countingLimitReader{r: gz, max: max, exceeded: exceeded}
		}
		return limited, exceeded, func() { _ = gz.Close() }, nil
	default:
		return nil, exceeded, func() {}, fmt.Errorf("%w: unsupported content encoding %q", errUnsupportedEncoding, strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))))
	}
}

var errUnsupportedEncoding = errors.New("unsupported content encoding")

type flushWriter struct {
	w http.ResponseWriter
	f http.Flusher
}

func (fw *flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	if fw.f != nil {
		fw.f.Flush()
	}
	return n, err
}

func (a *App) handleInfoRefs(w http.ResponseWriter, r *http.Request) {
	service := r.URL.Query().Get("service")
	if service != "git-upload-pack" && service != "git-receive-pack" {
		http.Error(w, "unsupported service", http.StatusBadRequest)
		return
	}
	if _, status, msg := a.authenticateGit(r, service == "git-receive-pack"); status != 0 {
		gitAuthError(w, status, msg)
		return
	}
	meta, ok := a.resolveGitRepo(w, r)
	if !ok {
		return
	}
	unlock := a.repos.LockRepo(meta.RepoID)
	defer unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	_ = a.repos.refreshLocalFromCloudLocked(ctx, meta)
	mirror, err := a.repos.ensureLocalGitLocked(ctx, meta)
	if err != nil {
		status, msg := gitCloudStatus(err)
		a.log.Warn("info/refs local repo failed", "repo", meta.RepoID, "err", err)
		http.Error(w, msg, status)
		return
	}
	sub := strings.TrimPrefix(service, "git-")
	cmd := a.git.Command(ctx, mirror, a.protocolEnv(r), sub, "--stateless-rpc", "--advertise-refs", mirror)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		a.log.Error("git advertise-refs failed", "repo", meta.RepoID, "err", err, "stderr", truncateLog(errBuf.String(), 500))
		http.Error(w, "git service failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-"+service+"-advertisement")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(serviceAdvertisementPrefix(service))
	_, _ = w.Write(out.Bytes())
}

func truncateLog(s string, n int) string {
	if len(s) > n {
		return s[:n] + "...(truncated)"
	}
	return s
}

func (a *App) handleUploadPack(w http.ResponseWriter, r *http.Request) {
	if _, status, msg := a.authenticateGit(r, false); status != 0 {
		gitAuthError(w, status, msg)
		return
	}
	meta, ok := a.resolveGitRepo(w, r)
	if !ok {
		return
	}
	stdin, bodyExceeded, closeIn, err := openRequestBodyLimited(r, w, maxFetchRequestBytes)
	if err != nil {
		status := http.StatusBadRequest
		msg := "invalid request body encoding"
		if errors.Is(err, errRequestBodyTooLarge) {
			status, msg = http.StatusRequestEntityTooLarge, "fetch request body too large"
		} else if errors.Is(err, errUnsupportedEncoding) {
			status, msg = http.StatusUnsupportedMediaType, "unsupported content encoding"
		}
		http.Error(w, msg, status)
		return
	}
	defer closeIn()
	unlock := a.repos.LockRepo(meta.RepoID)
	defer unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	_ = a.repos.refreshLocalFromCloudLocked(ctx, meta)
	mirror, err := a.repos.ensureLocalGitLocked(ctx, meta)
	if err != nil {
		status, msg := gitCloudStatus(err)
		http.Error(w, msg, status)
		return
	}
	cmd := a.git.Command(ctx, mirror, a.protocolEnv(r), "upload-pack", "--stateless-rpc", mirror)
	var errBuf bytes.Buffer
	cmd.Stdin = stdin
	cmd.Stderr = &errBuf
	fw := &flushWriter{w: w, f: nil}
	if fl, ok := w.(http.Flusher); ok {
		fw.f = fl
	}
	w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	cmd.Stdout = fw
	if err := cmd.Run(); err != nil {
		if bodyExceeded.Load() {
			a.log.Warn("upload-pack request exceeded fetch body limit", "repo", meta.RepoID, "limit", int64(maxFetchRequestBytes))
			return
		}
		a.log.Warn("git upload-pack failed", "repo", meta.RepoID, "err", err, "stderr", truncateLog(errBuf.String(), 500))
	}
}

func (a *App) handleReceivePack(w http.ResponseWriter, r *http.Request) {
	if _, status, msg := a.authenticateGit(r, true); status != 0 {
		gitAuthError(w, status, msg)
		return
	}
	meta, ok := a.resolveGitRepo(w, r)
	if !ok {
		return
	}
	select {
	case a.pushSem <- struct{}{}:
		defer func() { <-a.pushSem }()
	case <-r.Context().Done():
		return
	}
	a.handlePush(w, r, meta)
}
