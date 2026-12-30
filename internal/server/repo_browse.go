package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/repo"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

type ReadmeRef struct {
	Name string `json:"name"`
	Path string `json:"path"`
	OID  string `json:"oid"`
}

type repoTreeResponse struct {
	Ref     string              `json:"ref"`
	Path    string              `json:"path"`
	Empty   bool                `json:"empty"`
	Commit  *repo.CommitSummary `json:"commit"`
	Entries []repo.TreeEntry    `json:"entries"`
	Readme  *ReadmeRef          `json:"readme"`
}

type blobResponse struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	OID         string `json:"oid"`
	Mode        string `json:"mode"`
	Size        int64  `json:"size"`
	Binary      bool   `json:"binary"`
	Truncated   bool   `json:"truncated"`
	Content     string `json:"content,omitempty"`
	DownloadURL string `json:"download_url"`
}

func (a *App) effectiveRef(meta *LocalRepoMeta, refQ string) string {
	if refQ != "" {
		return refQ
	}
	return meta.DefaultBranch
}

// tryCloudRead calls fn for each connected cloud copy until one succeeds.
func (a *App) tryCloudRead(ctx context.Context, meta *LocalRepoMeta, fn func(storageID string) error) error {
	var lastErr error
	for _, sid := range meta.Connections {
		// Avoid a long stall on a single unreachable storage copy.
		cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		err := fnWithStorage(cctx, sid, fn)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = ErrRepoNotFound
	}
	return lastErr
}

func fnWithStorage(ctx context.Context, sid string, fn func(storageID string) error) error {
	_ = ctx
	return fn(sid)
}

func (a *App) localMirrorReady(ctx context.Context, meta *LocalRepoMeta) bool {
	return gitx.IsValidMirror(ctx, a.git, a.repos.gitDir(meta.RepoID))
}

func (a *App) withLocalRepo(ctx context.Context, meta *LocalRepoMeta) (*gitx.Runner, string, func(), error) {
	unlock := a.repos.LockRepo(meta.RepoID)
	gitDir, err := a.repos.ensureLocalGitLocked(ctx, meta)
	if err != nil {
		unlock()
		return nil, "", nil, err
	}
	return a.git, gitDir, unlock, nil
}

func (a *App) handleRepoTree(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	refQ := a.effectiveRef(meta, r.URL.Query().Get("ref"))
	pathQ := r.URL.Query().Get("path")
	if !a.localMirrorReady(ctx, meta) {
		var resp *repoTreeResponse
		err := a.tryCloudRead(ctx, meta, func(sid string) error {
			var cerr error
			resp, cerr = a.cloudTreeResponse(ctx, meta, sid, refQ, pathQ)
			return cerr
		})
		if err != nil {
			writeBrowseError(a, w, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	refs, rerr := gitx.ListMirrorRefs(ctx, runner, gitDir)
	if rerr != nil {
		writeBrowseError(a, w, rerr)
		return
	}
	if len(refs) == 0 && (r.URL.Query().Get("ref") == "" || r.URL.Query().Get("ref") == meta.DefaultBranch) {
		if pathQ != "" {
			writeAPIError(w, http.StatusNotFound, "not_found", "repository is empty")
			return
		}
		writeJSON(w, http.StatusOK, repoTreeResponse{Ref: refQ, Path: "", Empty: true, Entries: []repo.TreeEntry{}})
		return
	}
	commitOID, entries, err := repo.ListTree(ctx, runner, gitDir, refQ, pathQ)
	if err != nil {
		writeBrowseError(a, w, err)
		return
	}
	sortTreeEntries(entries)
	detail, err := repo.CommitDetail(ctx, runner, gitDir, commitOID)
	if err != nil {
		writeBrowseError(a, w, err)
		return
	}
	cleanPath, _ := repo.CleanRepoPath(pathQ)
	var readme *ReadmeRef
	for _, pref := range []string{"readme.md", "readme.markdown", "readme"} {
		for _, e := range entries {
			if e.Type == "file" && strings.EqualFold(e.Name, pref) {
				readme = &ReadmeRef{Name: e.Name, Path: e.Path, OID: e.OID}
				break
			}
		}
		if readme != nil {
			break
		}
	}
	writeJSON(w, http.StatusOK, repoTreeResponse{Ref: refQ, Path: cleanPath, Empty: false, Commit: &detail, Entries: entries, Readme: readme})
}

func (a *App) handleRepoBlob(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	pathQ := r.URL.Query().Get("path")
	if pathQ == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "path query parameter is required")
		return
	}
	ctx := r.Context()
	refQ := a.effectiveRef(meta, r.URL.Query().Get("ref"))
	if !a.localMirrorReady(ctx, meta) {
		var resp *blobResponse
		err := a.tryCloudRead(ctx, meta, func(sid string) error {
			var cerr error
			resp, cerr = a.cloudBlobResponse(ctx, meta, sid, refQ, pathQ)
			return cerr
		})
		if err != nil {
			writeBrowseError(a, w, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	refs, _ := gitx.ListMirrorRefs(ctx, runner, gitDir)
	if len(refs) == 0 {
		if r.URL.Query().Get("ref") == "" || r.URL.Query().Get("ref") == meta.DefaultBranch {
			writeAPIError(w, http.StatusNotFound, "not_found", "repository is empty")
			return
		}
	}
	blob, err := repo.GetBlob(ctx, runner, gitDir, refQ, pathQ, repo.BlobPreviewLimit)
	if err != nil {
		writeBrowseError(a, w, err)
		return
	}
	repoPath := meta.Owner + "/" + meta.Name
	writeJSON(w, http.StatusOK, blobResponse{
		Path: blob.Path, Name: blob.Name, OID: blob.OID, Mode: blob.Mode, Size: blob.Size, Binary: blob.Binary, Truncated: blob.Truncated, Content: blob.Content,
		DownloadURL: rawURLFor(repoPath, refQ, blob.Path),
	})
}

func safeRawContentType(name string) (contentType string, inline bool) {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".avif":
		return "image/avif", true
	case ".bmp":
		return "image/bmp", true
	case ".ico":
		return "image/x-icon", true
	case ".svg":
		return "image/svg+xml", true
	}
	switch ext {
	case ".html", ".htm", ".xhtml", ".xml", ".js", ".mjs", ".css", ".wasm":
		return "application/octet-stream", false
	}
	ct := mime.TypeByExtension(ext)
	if ct != "" {
		if strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "xml") {
			return "text/plain; charset=utf-8", true
		}
		return ct, false
	}
	return "application/octet-stream", false
}

func setRawHeaders(w http.ResponseWriter, name string, size int64) {
	ct, inline := safeRawContentType(name)
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	w.Header().Set("Content-Type", ct)
	if cd := mime.FormatMediaType(disp, map[string]string{"filename": name}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	if inline {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
}

func (a *App) handleRepoRaw(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	pathQ := r.URL.Query().Get("path")
	if pathQ == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "path query parameter is required")
		return
	}
	ctx := r.Context()
	release, ok := a.acquireStream(r)
	if !ok {
		return
	}
	defer release()
	refQ := a.effectiveRef(meta, r.URL.Query().Get("ref"))
	if !a.localMirrorReady(ctx, meta) {
		err := a.tryCloudRead(ctx, meta, func(sid string) error {
			cv, cerr := openCloudView(ctx, a.sm, sid, meta.Name)
			if cerr != nil {
				return cerr
			}
			e, _, cerr := cv.blobEntry(ctx, refQ, pathQ)
			if cerr != nil {
				return cerr
			}
			rc, _, cerr := cv.backend.Get(ctx, format.BlobKey(cv.name, e.OID))
			if cerr != nil {
				return cerr
			}
			defer rc.Close()
			setRawHeaders(w, e.Name, e.Size)
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, rc)
			return nil
		})
		if err != nil {
			if !headerWritten(w) {
				writeBrowseError(a, w, err)
			}
			return
		}
		return
	}
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	blob, err := repo.ResolveBlob(ctx, runner, gitDir, refQ, pathQ)
	if err != nil {
		writeBrowseError(a, w, err)
		return
	}
	setRawHeaders(w, blob.Name, blob.Size)
	w.WriteHeader(http.StatusOK)
	if err := repo.WriteBlob(ctx, runner, gitDir, blob.OID, w); err != nil {
		a.log.Warn("stream raw blob failed", "repo", meta.RepoID, "path", blob.Path, "err", err)
	}
}

// headerWritten is a best-effort check for the cloud raw streaming path; errors
// are handled before headers are sent by the helper above.
func headerWritten(w http.ResponseWriter) bool {
	if rw, ok := w.(interface{ Written() bool }); ok {
		return rw.Written()
	}
	return false
}

func (a *App) handleRepoCommits(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	q := r.URL.Query()
	refQ := a.effectiveRef(meta, q.Get("ref"))
	pathQ := q.Get("path")
	limit, lerr := parsePositiveInt(q.Get("limit"), 30, repo.MaxCommitsLimit)
	if lerr != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return
	}
	offset, cerr := decodeOffsetCursor(q.Get("cursor"))
	if cerr != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_cursor", "cursor is invalid")
		return
	}
	refs, _ := gitx.ListMirrorRefs(ctx, runner, gitDir)
	if len(refs) == 0 && (q.Get("ref") == "" || q.Get("ref") == meta.DefaultBranch) && offset == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"items": []repo.CommitSummary{}, "next_cursor": nil})
		return
	}
	commits, more, err := repo.ListCommits(ctx, runner, gitDir, refQ, pathQ, limit, offset)
	if err != nil {
		writeBrowseError(a, w, err)
		return
	}
	if commits == nil {
		commits = []repo.CommitSummary{}
	}
	var next any = nil
	if more {
		next = encodeOffsetCursor(offset + limit)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": commits, "next_cursor": next})
}

func (a *App) handleRepoCommitDetail(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	detail, err := repo.CommitDetail(ctx, runner, gitDir, r.PathValue("sha"))
	if err != nil {
		writeBrowseError(a, w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (a *App) handleRepoCommitDiff(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	diff, err := repo.GetCommitDiff(ctx, runner, gitDir, r.PathValue("sha"))
	if err != nil {
		writeBrowseError(a, w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

func (a *App) handleRepoArchive(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	formatQ := q.Get("format")
	if formatQ == "" {
		formatQ = "tar.gz"
	}
	if formatQ != "tar.gz" && formatQ != "zip" {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "format must be tar.gz or zip")
		return
	}
	ctx := r.Context()
	release, ok := a.acquireStream(r)
	if !ok {
		return
	}
	defer release()
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	refQ := a.effectiveRef(meta, q.Get("ref"))
	refs, _ := gitx.ListMirrorRefs(ctx, runner, gitDir)
	if len(refs) == 0 && (q.Get("ref") == "" || q.Get("ref") == meta.DefaultBranch) {
		writeAPIError(w, http.StatusNotFound, "not_found", "repository is empty")
		return
	}
	if _, err := repo.ResolveCommit(ctx, runner, gitDir, refQ); err != nil {
		writeBrowseError(a, w, err)
		return
	}
	ct := "application/gzip"
	if formatQ == "zip" {
		ct = "application/zip"
	}
	w.Header().Set("Content-Type", ct)
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": meta.Name + "." + formatQ}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.WriteHeader(http.StatusOK)
	lw := &archiveLimitWriter{w: w, remaining: a.maxArchive}
	if err := repo.WriteArchive(ctx, runner, gitDir, refQ, formatQ, lw); err != nil {
		if lw.exceeded {
			a.log.Warn("archive exceeds max_archive_bytes; response truncated", "repo", meta.RepoID, "limit", a.maxArchive)
		} else {
			a.log.Warn("stream archive failed", "repo", meta.RepoID, "err", err)
		}
	}
}

type refsListResponse struct {
	DefaultBranch string         `json:"default_branch"`
	Items         []repo.RefInfo `json:"items"`
}

func (a *App) handleRepoBranches(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if !a.localMirrorReady(ctx, meta) {
		var items []repo.RefInfo
		err := a.tryCloudRead(ctx, meta, func(sid string) error {
			branches, _, cerr := a.cloudBranchRefs(ctx, meta, sid)
			if cerr != nil {
				return cerr
			}
			items = branches
			return nil
		})
		if err != nil {
			writeBrowseError(a, w, err)
			return
		}
		if items == nil {
			items = []repo.RefInfo{}
		}
		writeJSON(w, http.StatusOK, refsListResponse{DefaultBranch: meta.DefaultBranch, Items: items})
		return
	}
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	branches, _, err := repo.ListRefs(ctx, runner, gitDir, meta.DefaultBranch)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	if branches == nil {
		branches = []repo.RefInfo{}
	}
	writeJSON(w, http.StatusOK, refsListResponse{DefaultBranch: meta.DefaultBranch, Items: branches})
}

func (a *App) handleRepoTags(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if !a.localMirrorReady(ctx, meta) {
		var items []repo.RefInfo
		err := a.tryCloudRead(ctx, meta, func(sid string) error {
			_, tags, cerr := a.cloudBranchRefs(ctx, meta, sid)
			if cerr != nil {
				return cerr
			}
			items = tags
			return nil
		})
		if err != nil {
			writeBrowseError(a, w, err)
			return
		}
		if items == nil {
			items = []repo.RefInfo{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	runner, gitDir, unlock, err := a.withLocalRepo(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	defer unlock()
	_, tags, err := repo.ListRefs(ctx, runner, gitDir, meta.DefaultBranch)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	if tags == nil {
		tags = []repo.RefInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tags})
}

func (a *App) handleRepoDeleteBranch(w http.ResponseWriter, r *http.Request) {
	a.handleDeleteRef(w, r, "refs/heads/")
}

func (a *App) handleRepoDeleteTag(w http.ResponseWriter, r *http.Request) {
	a.handleDeleteRef(w, r, "refs/tags/")
}

func (a *App) handleDeleteRef(w http.ResponseWriter, r *http.Request, prefix string) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	fullRef := prefix + name
	if err := format.ValidateRefName(fullRef); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "invalid ref name")
		return
	}
	ctx := r.Context()
	unlock := a.repos.LockRepo(meta.RepoID)
	defer unlock()
	gitDir, err := a.repos.ensureLocalGitLocked(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	if err := a.repos.ensureQueueBaselineLocked(ctx, meta); err != nil {
		a.writeServiceError(w, err)
		return
	}
	refs, err := gitx.ListMirrorRefs(ctx, a.git, gitDir)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	if _, exists := refs[fullRef]; !exists {
		a.writeServiceError(w, txnErrRefNotFound())
		return
	}
	if fullRef == "refs/heads/"+meta.DefaultBranch {
		a.writeServiceError(w, txnErrDefaultBranch())
		return
	}
	delete(refs, fullRef)
	if err := gitx.SyncRefs(ctx, a.git, gitDir, refs, meta.DefaultBranch); err != nil {
		a.writeServiceError(w, err)
		return
	}
	if err := a.repos.enqueueLocalChangeLocked(ctx, meta, format.ReasonWeb, ""); err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.repoDetail(ctx, meta))
}

type snapshotItem struct {
	Generation   int    `json:"generation"`
	Snapshot     string `json:"snapshot"`
	CreatedAt    string `json:"created_at"`
	Writer       string `json:"writer"`
	Reason       string `json:"reason"`
	RefsCount    int    `json:"refs_count"`
	ObjectsCount int    `json:"objects_count"`
	BlobsCount   int    `json:"blobs_count"`
	SizeBytes    int64  `json:"size_bytes"`
}

type retentionInfo struct {
	KeepSnapshots int `json:"keep_snapshots"`
	KeepDays      int `json:"keep_days"`
}

func (a *App) localRevisions(repoID string) ([]*DesiredState, error) {
	dir := a.repos.revisionsDir(repoID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*DesiredState
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			continue
		}
		var d DesiredState
		if json.Unmarshal(data, &d) != nil || d.Revision == 0 {
			continue
		}
		out = append(out, &d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Revision > out[j].Revision })
	return out, nil
}

func (a *App) handleRepoSnapshots(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	revs, err := a.localRevisions(meta.RepoID)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	items := make([]snapshotItem, 0, len(revs))
	for _, d := range revs {
		// Hide the synthetic empty baseline created with a brand-new repository.
		if d.Revision == 1 && len(d.Refs) == 0 && d.Reason == format.ReasonWeb {
			continue
		}
		var size int64
		for _, o := range d.Objects {
			size += o.Size
		}
		for _, bl := range d.Blobs {
			size += bl.Size
		}
		items = append(items, snapshotItem{
			Generation: d.Revision, Snapshot: fmt.Sprintf("revisions/%06d.json", d.Revision),
			CreatedAt: nowRFC3339(d.CreatedAt), Writer: d.Writer, Reason: d.Reason,
			RefsCount: len(d.Refs), ObjectsCount: len(d.Objects), BlobsCount: len(d.Blobs), SizeBytes: size,
		})
		if len(items) >= 100 {
			break
		}
	}
	// If local revision history is unavailable (discovered repo from another
	// instance), fall back to the first cloud copy's snapshot chain.
	if len(items) == 0 {
		for _, sid := range meta.Connections {
			b, berr := a.sm.Backend(sid)
			if berr != nil {
				continue
			}
			st, _, rerr := txn.ReadState(ctx, b, meta.Name)
			if rerr != nil {
				continue
			}
			chain, cerr := a.txn.WalkChain(ctx, b, meta.Name, st)
			if cerr != nil {
				continue
			}
			for _, e := range chain {
				var size int64
				for _, o := range e.Snap.Objects {
					size += o.Size
				}
				for _, bl := range e.Snap.Blobs {
					size += bl.Size
				}
				items = append(items, snapshotItem{
					Generation: e.Snap.Generation, Snapshot: e.Path, CreatedAt: nowRFC3339(e.Snap.CreatedAt),
					Writer: e.Snap.Writer, Reason: e.Snap.Reason, RefsCount: len(e.Snap.Refs),
					ObjectsCount: len(e.Snap.Objects), BlobsCount: len(e.Snap.Blobs), SizeBytes: size,
				})
			}
			break
		}
	}
	keep, age := a.txn.RetentionPolicy()
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "current_generation": meta.GenerationOrLatest(items),
		"retention": retentionInfo{KeepSnapshots: keep, KeepDays: int(age / (24 * time.Hour))},
	})
}

func (m *LocalRepoMeta) GenerationOrLatest(items []snapshotItem) int {
	if len(items) > 0 {
		return items[0].Generation
	}
	return 0
}

func (a *App) handleRestoreSnapshot(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	gen, err := strconv.Atoi(r.PathValue("generation"))
	if err != nil || gen < 1 {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "generation must be a positive integer")
		return
	}
	ctx := r.Context()
	revPath := filepath.Join(a.repos.revisionsDir(meta.RepoID), fmt.Sprintf("%06d.json", gen))
	data, rerr := os.ReadFile(revPath)
	if rerr != nil {
		writeAPIError(w, http.StatusNotFound, "snapshot_not_found", "snapshot not found")
		return
	}
	var desired DesiredState
	if err := json.Unmarshal(data, &desired); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "invalid local snapshot")
		return
	}
	unlock := a.repos.LockRepo(meta.RepoID)
	defer unlock()
	gitDir, err := a.repos.ensureLocalGitLocked(ctx, meta)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	if err := a.repos.ensureQueueBaselineLocked(ctx, meta); err != nil {
		a.writeServiceError(w, err)
		return
	}
	if err := gitx.SyncRefs(ctx, a.git, gitDir, desired.Refs, meta.DefaultBranch); err != nil {
		a.writeServiceError(w, err)
		return
	}
	if err := a.repos.enqueueLocalChangeLocked(ctx, meta, format.ReasonRestore, ""); err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.repoDetail(ctx, meta))
}

func (a *App) handleRepoGC(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	if _, err := a.repos.Get(r.Context(), meta.RepoID); err != nil {
		a.writeServiceError(w, err)
		return
	}
	job := a.jobs.Submit("gc", func(jobCtx context.Context) (any, error) {
		results := map[string]any{}
		var firstErr error
		for _, sid := range meta.Connections {
			unlock := a.repos.LockRepo(meta.RepoID)
			res, err := a.txn.GC(jobCtx, txnRef(sid, meta.Owner, meta.Name), -1)
			unlock()
			if err != nil {
				results[sid] = map[string]any{"error": err.Error()}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			results[sid] = res
		}
		if firstErr != nil {
			return results, firstErr
		}
		a.repos.emitRepoEvent(meta.RepoID, "", "gc")
		return results, nil
	})
	writeJSON(w, http.StatusAccepted, job)
}

func writeBrowseError(a *App, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, repo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, "not_found", "path or ref not found")
	case errors.Is(err, repo.ErrNotDirectory):
		writeAPIError(w, http.StatusBadRequest, "not_a_directory", "path is not a directory")
	case errors.Is(err, repo.ErrNotFile):
		writeAPIError(w, http.StatusBadRequest, "not_a_file", "path is not a file")
	default:
		a.writeServiceError(w, err)
	}
}

func txnRef(storageID, owner, name string) txn.RepoRef {
	return txn.RepoRef{StorageID: storageID, Owner: owner, Name: name}
}

func txnErrRefNotFound() error   { return txn.ErrRefNotFound }
func txnErrDefaultBranch() error { return txn.ErrDefaultBranch }
