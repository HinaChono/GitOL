package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/server/auth"
	"github.com/HinaChono/GitOL/internal/server/tlsutil"
	"github.com/HinaChono/GitOL/internal/version"
)

type cryptoStatusView struct {
	GoVersion        string   `json:"go_version"`
	TLSEnabled       bool     `json:"tls_enabled"`
	RequirePQ        bool     `json:"require_pq"`
	MinTLSVersion    string   `json:"min_tls_version"`
	Curves           []string `json:"curves"`
	CertKeyAlgorithm string   `json:"cert_key_algorithm,omitempty"`
	IsPQCert         bool     `json:"is_pq_cert"`
	Policy           string   `json:"policy"`
	Warnings         []string `json:"warnings,omitempty"`
}

func (a *App) cryptoStatus() cryptoStatusView {
	info := a.TLSInfo()
	requirePQ := a.cfg.Server.RequirePQ()
	v := cryptoStatusView{GoVersion: runtime.Version(), TLSEnabled: a.cfg.Server.TLSEnabled, RequirePQ: requirePQ, MinTLSVersion: "TLS 1.3"}
	if requirePQ {
		v.Curves = []string{"X25519MLKEM768"}
		v.Policy = "TLS 1.3 only; hybrid post-quantum key exchange X25519MLKEM768 only (no classical fallback)"
	} else {
		v.Curves = []string{"X25519MLKEM768", "X25519", "P-256"}
		v.Policy = "TLS 1.3 with classical fallback enabled (tls_require_pq=false)"
		v.Warnings = append(v.Warnings, "tls_require_pq=false enables classical key exchange fallback; not recommended")
	}
	if info.CertKeyAlgorithm != "" {
		v.CertKeyAlgorithm = info.CertKeyAlgorithm
		v.IsPQCert = info.IsPQCert
	}
	v.Warnings = append(v.Warnings, info.Warnings...)
	if !v.TLSEnabled {
		v.Warnings = append(v.Warnings, "built-in TLS is disabled; terminate TLS 1.3 with X25519MLKEM768 at a post-quantum capable reverse proxy")
	}
	v.Warnings = dedupeStrings(v.Warnings)
	return v
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func (a *App) handleSystemStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	ctx := r.Context()
	views := a.sm.ListViews(ctx)
	entryMetas := a.repos.metasSorted()
	counts := map[string]int{}
	var incomplete []string
	for _, meta := range entryMetas {
		for _, sid := range meta.Connections {
			counts[sid]++
		}
	}
	for i := range views {
		views[i].RepoCount = counts[views[i].ID]
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	if incomplete == nil {
		incomplete = []string{}
	}
	jobs := a.jobs.ListRecent()
	if len(jobs) > 20 {
		jobs = jobs[:20]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": version.Version, "commit": version.Commit, "go_version": runtime.Version(), "default_owner": a.cfg.Server.DefaultOwner,
		"git_version": a.git.Version, "public_url": a.cfg.Server.PublicURL, "bind": a.cfg.Server.Bind,
		"uptime_seconds": int64(a.now().Sub(a.startedAt).Seconds()),
		"cache":          map[string]any{"max_bytes": a.cache.MaxBytes, "used_bytes": a.cache.UsedBytes()},
		"storages":       views, "jobs": jobs, "incomplete": incomplete,
		"crypto": a.cryptoStatus(),
	})
}

func (a *App) handleCacheRebuild(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	job := a.jobs.Submit("cache_rebuild", func(ctx context.Context) (any, error) {
		if err := a.cache.Rebuild(); err != nil {
			return nil, err
		}
		return map[string]any{"rebuilt": true}, nil
	})
	writeJSON(w, http.StatusAccepted, job)
}

func (a *App) handleGetJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	job, ok := a.jobs.Get(r.PathValue("id"))
	if !ok {
		writeAPIError(w, http.StatusNotFound, "job_not_found", "job not found")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "streaming_unsupported", "streaming is not supported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "retry: 3000\n\n")
	fl.Flush()
	ch, cancel := a.hub.Subscribe()
	defer cancel()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(msg); err != nil {
				return
			}
			fl.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// silence unused imports that are used by future audit additions
var _ = errors.Is
var _ = strings.TrimSpace
var _ = tlsutil.DefaultCertDays
var _ auth.Scope
var _ = time.Now
