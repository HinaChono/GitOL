package server

import (
	"errors"
	"net/http"

	"github.com/HinaChono/GitOL/internal/core/storage"
)

type probeHTTPView struct {
	Tier         string                `json:"tier"`
	Mode         string                `json:"mode"`
	Capabilities *storage.Capabilities `json:"capabilities,omitempty"`
	Warnings     []string              `json:"warnings,omitempty"`
}

type probeHTTPResponse struct {
	OK    bool            `json:"ok"`
	Probe *probeHTTPView  `json:"probe,omitempty"`
	Error *apiErrorDetail `json:"error,omitempty"`
}

func probeErrorDetail(err error) apiErrorDetail {
	switch {
	case errors.Is(err, ErrStorageUnauthorized), errors.Is(err, storage.ErrUnauthorized):
		return apiErrorDetail{Code: "storage_unauthorized", Message: "storage authentication failed"}
	case errors.Is(err, ErrStorageConfigInvalid):
		return apiErrorDetail{Code: "invalid_storage_config", Message: err.Error()}
	case errors.Is(err, ErrStorageUnavailable):
		return apiErrorDetail{Code: "storage_unavailable", Message: "storage is unavailable"}
	case errors.Is(err, ErrStorageIncomplete):
		return apiErrorDetail{Code: "storage_incomplete", Message: "storage root is incomplete"}
	case errors.Is(err, ErrStorageInvalid):
		return apiErrorDetail{Code: "storage_invalid", Message: "storage manifest is invalid"}
	default:
		return apiErrorDetail{Code: "probe_failed", Message: err.Error()}
	}
}

func probeResultResponse(res storage.ProbeResult, err error) probeHTTPResponse {
	if err != nil {
		d := probeErrorDetail(err)
		return probeHTTPResponse{OK: false, Error: &d}
	}
	caps := res.Capabilities
	return probeHTTPResponse{OK: true, Probe: &probeHTTPView{Tier: string(res.Tier), Mode: string(res.PreferredMode), Capabilities: &caps, Warnings: res.Warnings}}
}

func (a *App) repoCountsByStorage(w http.ResponseWriter, r *http.Request) map[string]int {
	counts := map[string]int{}
	for _, meta := range a.repos.metasSorted() {
		for _, sid := range meta.Connections {
			counts[sid]++
		}
	}
	_ = w
	_ = r
	return counts
}

func (a *App) handleListStorages(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	views := a.sm.ListViews(r.Context())
	counts := a.repoCountsByStorage(w, r)
	for i := range views {
		views[i].RepoCount = counts[views[i].ID]
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": views})
}

func (a *App) handleGetStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	id := r.PathValue("id")
	view, err := a.sm.View(r.Context(), id)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	view.RepoCount = a.repoCountsByStorage(w, r)[id]
	writeJSON(w, http.StatusOK, view)
}

func (a *App) handleCreateStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	var in StorageInput
	if !decodeJSON(w, r, &in) {
		return
	}
	view, err := a.sm.Add(r.Context(), in)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	a.catalog.Invalidate()
	_ = a.repos.DiscoverStorage(r.Context(), view.ID)
	a.hub.Broadcast("storage.changed", map[string]any{"id": view.ID, "action": "created"})
	writeJSON(w, http.StatusCreated, view)
}

func (a *App) handleUpdateStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	id := r.PathValue("id")
	var patch StoragePatch
	if !decodeJSON(w, r, &patch) {
		return
	}
	view, err := a.sm.Update(r.Context(), id, patch)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	a.catalog.Invalidate()
	_ = a.repos.DiscoverStorage(r.Context(), id)
	a.hub.Broadcast("storage.changed", map[string]any{"id": id, "action": "updated"})
	writeJSON(w, http.StatusOK, view)
}

func (a *App) handleDeleteStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	id := r.PathValue("id")
	if err := a.sm.Delete(r.Context(), id); err != nil {
		a.writeServiceError(w, err)
		return
	}
	a.catalog.Invalidate()
	a.hub.Broadcast("storage.changed", map[string]any{"id": id, "action": "deleted"})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleTestStorageCandidate(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	var in StorageInput
	if !decodeJSON(w, r, &in) {
		return
	}
	res, err := a.sm.ProbeCandidate(r.Context(), in)
	writeJSON(w, http.StatusOK, probeResultResponse(res, err))
}

func (a *App) handleTestStorageSaved(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	id := r.PathValue("id")
	res, err := a.sm.ProbeSaved(r.Context(), id)
	if err != nil && errors.Is(err, ErrStorageNotFound) {
		a.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, probeResultResponse(res, err))
}

func (a *App) handleRefreshStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.apiAuth(w, r, true, ""); !ok {
		return
	}
	id := r.PathValue("id")
	view, err := a.sm.Refresh(r.Context(), id)
	if err != nil {
		a.writeServiceError(w, err)
		return
	}
	a.catalog.Invalidate()
	_ = a.repos.DiscoverStorage(r.Context(), id)
	view.RepoCount = a.repoCountsByStorage(w, r)[id]
	writeJSON(w, http.StatusOK, view)
}
