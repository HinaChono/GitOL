package server

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

// ConnectionView is the API view of one cloud copy of a logical repository.
type ConnectionView struct {
	Storage            string  `json:"storage"`
	Type               string  `json:"type,omitempty"`
	StorageDescription string  `json:"storage_description,omitempty"`
	Coordination       string  `json:"coordination,omitempty"`
	Tier               string  `json:"tier,omitempty"`
	Mode               string  `json:"mode,omitempty"`
	ProbeState         string  `json:"probe_state,omitempty"`
	Status             string  `json:"status"` // idle, queued, uploading, error
	PendingFiles       int     `json:"pending_files"`
	PendingBytes       int64   `json:"pending_bytes"`
	LastError          string  `json:"last_error,omitempty"`
	Attempts           int     `json:"attempts,omitempty"`
	DesiredRevision    int     `json:"desired_revision"`
	SyncedRevision     int     `json:"synced_revision"`
	Generation         int     `json:"generation"`
	UpdatedAt          string  `json:"updated_at,omitempty"`
	LastSyncedAt       *string `json:"last_synced_at,omitempty"`
}

type RepoListItem struct {
	RepoID        string           `json:"repo_id"`
	Owner         string           `json:"owner"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	DefaultBranch string           `json:"default_branch"`
	ObjectFormat  string           `json:"object_format"`
	Connections   []ConnectionView `json:"connections"`
	SyncStatus    string           `json:"sync_status"`
	Generation    int              `json:"generation"`
	Empty         bool             `json:"empty"`
	UpdatedAt     string           `json:"updated_at"`
}

type RepoDetail struct {
	RepoID        string           `json:"repo_id"`
	Owner         string           `json:"owner"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	DefaultBranch string           `json:"default_branch"`
	ObjectFormat  string           `json:"object_format"`
	Connections   []ConnectionView `json:"connections"`
	SyncStatus    string           `json:"sync_status"`
	Generation    int              `json:"generation"`
	Empty         bool             `json:"empty"`
	CreatedAt     string           `json:"created_at"`
	UpdatedAt     string           `json:"updated_at"`
	CloneURL      string           `json:"clone_url"`
}

func (a *App) cloneURL(owner, name string) string {
	return strings.TrimRight(a.cfg.Server.PublicURL, "/") + "/" + owner + "/" + name + ".git"
}

func (a *App) connectionViews(ctx context.Context, meta *LocalRepoMeta) ([]ConnectionView, string, int) {
	views := a.sm.ListViews(ctx)
	viewByID := map[string]StorageView{}
	for _, v := range views {
		viewByID[v.ID] = v
	}
	q, _ := a.repos.loadQueue(meta.RepoID)
	desiredRev := 0
	if q != nil && q.Desired != nil {
		desiredRev = q.Desired.Revision
	}
	conns := make([]ConnectionView, 0, len(meta.Connections))
	summary := "synced"
	maxGen := 0
	for _, sid := range meta.Connections {
		cv := ConnectionView{Storage: sid, Status: "idle", DesiredRevision: desiredRev}
		if v, ok := viewByID[sid]; ok {
			cv.Type, cv.StorageDescription, cv.Coordination = v.Type, v.Description, v.Coordination
			cv.Tier, cv.Mode, cv.ProbeState = v.Probe.Tier, v.Probe.Mode, v.Probe.State
		} else {
			cv.Type = "missing"
		}
		if q != nil {
			if t := q.Targets[sid]; t != nil {
				cv.Status = t.Status
				if cv.Status == "idle" && q.Desired != nil && t.DesiredRevision != q.Desired.Revision {
					cv.Status = "queued"
				}
				cv.PendingFiles = len(t.Pending)
				for _, f := range t.Pending {
					cv.PendingBytes += f.Size
				}
				cv.LastError = t.LastError
				cv.Attempts = t.Attempts
				cv.SyncedRevision = t.DesiredRevision
				cv.Generation = t.CommittedGeneration
				if !t.UpdatedAt.IsZero() {
					cv.UpdatedAt = nowRFC3339(t.UpdatedAt)
				}
				if t.LastSyncedAt != nil {
					s := nowRFC3339(*t.LastSyncedAt)
					cv.LastSyncedAt = &s
				}
				if t.CommittedGeneration > maxGen {
					maxGen = t.CommittedGeneration
				}
			} else if desiredRev > 0 {
				cv.Status = "unknown"
			}
		}
		// Connection not present in local queue (e.g. discovered externally with
		// no local changes yet) is considered idle/connected.
		switch cv.Status {
		case "error":
			summary = "error"
		case "queued", "uploading", "unknown":
			if summary != "error" {
				summary = "pending"
			}
		}
		conns = append(conns, cv)
	}
	if len(conns) == 0 {
		summary = "unconfigured"
	}
	return conns, summary, maxGen
}

func (a *App) repoIsEmpty(ctx context.Context, meta *LocalRepoMeta, fallbackGen int) bool {
	if q, _ := a.repos.loadQueue(meta.RepoID); q != nil && q.Desired != nil {
		return len(q.Desired.Refs) == 0
	}
	gitDir := a.repos.gitDir(meta.RepoID)
	if a.localMirrorReady(ctx, meta) {
		if refs, err := gitx.ListMirrorRefs(ctx, a.git, gitDir); err == nil {
			return len(refs) == 0
		}
	}
	return fallbackGen == 0
}

func (a *App) repoDetail(ctx context.Context, meta *LocalRepoMeta) RepoDetail {
	conns, summary, gen := a.connectionViews(ctx, meta)
	return RepoDetail{
		RepoID: meta.RepoID, Owner: meta.Owner, Name: meta.Name, Description: meta.Description,
		DefaultBranch: meta.DefaultBranch, ObjectFormat: meta.ObjectFormat,
		Connections: conns, SyncStatus: summary, Generation: gen, Empty: a.repoIsEmpty(ctx, meta, gen),
		CreatedAt: nowRFC3339(meta.CreatedAt), UpdatedAt: nowRFC3339(meta.UpdatedAt),
		CloneURL: a.cloneURL(meta.Owner, meta.Name),
	}
}

func (a *App) handleListRepos(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	ctx := r.Context()
	metas := a.repos.metasSorted()
	qFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	items := make([]RepoListItem, 0, len(metas))
	for _, meta := range metas {
		if qFilter != "" && !strings.Contains(strings.ToLower(meta.Name), qFilter) &&
			!strings.Contains(strings.ToLower(meta.Description), qFilter) &&
			!strings.Contains(strings.ToLower(meta.Owner), qFilter) {
			continue
		}
		conns, summary, gen := a.connectionViews(ctx, meta)
		items = append(items, RepoListItem{
			RepoID: meta.RepoID, Owner: meta.Owner, Name: meta.Name, Description: meta.Description,
			DefaultBranch: meta.DefaultBranch, ObjectFormat: meta.ObjectFormat,
			Connections: conns, SyncStatus: summary, Generation: gen, Empty: a.repoIsEmpty(ctx, meta, gen), UpdatedAt: nowRFC3339(meta.UpdatedAt),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Owner != items[j].Owner {
			return items[i].Owner < items[j].Owner
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type createRepoRequest struct {
	Storage       string   `json:"storage"`
	Storages      []string `json:"storages"`
	Owner         string   `json:"owner"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	DefaultBranch string   `json:"default_branch"`
	ObjectFormat  string   `json:"object_format"`
}

func (a *App) handleCreateRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	var req createRepoRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Owner == "" {
		req.Owner = a.cfg.Server.DefaultOwner
	}
	meta, err := a.repos.CreateRepo(r.Context(), req, a.cfg.Server.DefaultOwner)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	a.catalog.Invalidate()
	writeJSON(w, http.StatusCreated, a.repoDetail(r.Context(), meta))
}

func (a *App) resolveRepoFromRequest(w http.ResponseWriter, r *http.Request) (*LocalRepoMeta, bool) {
	owner := r.PathValue("owner")
	name := r.PathValue("repo")
	meta, err := a.repos.Resolve(r.Context(), owner, name)
	if err != nil {
		a.writeServiceError(w, err)
		return nil, false
	}
	return meta, true
}

func (a *App) handleGetRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeRead); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, a.repoDetail(r.Context(), meta))
}

type repoPatchRequest struct {
	Owner         *string `json:"owner"`
	Description   *string `json:"description"`
	DefaultBranch *string `json:"default_branch"`
}

func (a *App) handlePatchRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	var req repoPatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Owner == nil && req.Description == nil && req.DefaultBranch == nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", "nothing to update")
		return
	}
	updated, err := a.repos.PatchRepo(r.Context(), meta, txn.MetaPatch{Owner: req.Owner, Description: req.Description, DefaultBranch: req.DefaultBranch})
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.repoDetail(r.Context(), updated))
}

func (a *App) handleDeleteRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	want := meta.Owner + "/" + meta.Name
	if r.URL.Query().Get("confirm") != want {
		writeAPIError(w, http.StatusBadRequest, "confirm_required", "confirm="+want+" is required to delete a repository")
		return
	}
	if err := a.repos.DeleteRepo(r.Context(), meta.RepoID); err != nil {
		a.writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type addConnectionRequest struct {
	Storage string `json:"storage"`
}

func (a *App) handleAddRepoConnection(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	var req addConnectionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := a.repos.AddConnection(r.Context(), meta.RepoID, req.Storage)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, a.repoDetail(r.Context(), updated))
}

func (a *App) handleRemoveRepoConnection(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	updated, err := a.repos.RemoveConnection(r.Context(), meta.RepoID, r.PathValue("storage"))
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.repoDetail(r.Context(), updated))
}

func (a *App) handleRetryRepoConnection(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, false, auth.ScopeWrite); !ok {
		return
	}
	meta, ok := a.resolveRepoFromRequest(w, r)
	if !ok {
		return
	}
	updated, err := a.repos.RetryConnection(r.Context(), meta.RepoID, r.PathValue("storage"))
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.repoDetail(r.Context(), updated))
}

func rawURLFor(repoRefPath, ref, filePath string) string {
	q := url.Values{}
	q.Set("ref", ref)
	q.Set("path", filePath)
	return "/api/v1/repos/" + repoRefPath + "/raw?" + q.Encode()
}

// ensure unused imports remain referenced when compiled with build tags.
var _ = format.SchemaState
