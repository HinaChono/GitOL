package server

import "net/http"

func (a *App) registerAPIRoutes(mux *http.ServeMux) {
	// Authentication and tokens
	mux.HandleFunc("POST /api/v1/auth/login", a.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", a.handleLogout)
	mux.HandleFunc("GET /api/v1/auth/me", a.handleMe)
	mux.HandleFunc("POST /api/v1/auth/password", a.handlePasswordChange)
	mux.HandleFunc("GET /api/v1/tokens", a.handleListTokens)
	mux.HandleFunc("POST /api/v1/tokens", a.handleCreateToken)
	mux.HandleFunc("DELETE /api/v1/tokens/{id}", a.handleRevokeToken)

	// Storage connections (no owner binding)
	mux.HandleFunc("GET /api/v1/storages", a.handleListStorages)
	mux.HandleFunc("POST /api/v1/storages", a.handleCreateStorage)
	mux.HandleFunc("POST /api/v1/storages/test", a.handleTestStorageCandidate)
	mux.HandleFunc("GET /api/v1/storages/{id}", a.handleGetStorage)
	mux.HandleFunc("PATCH /api/v1/storages/{id}", a.handleUpdateStorage)
	mux.HandleFunc("DELETE /api/v1/storages/{id}", a.handleDeleteStorage)
	mux.HandleFunc("POST /api/v1/storages/{id}/test", a.handleTestStorageSaved)
	mux.HandleFunc("POST /api/v1/storages/{id}/refresh", a.handleRefreshStorage)

	// Logical repositories and cloud connections
	mux.HandleFunc("GET /api/v1/repos", a.handleListRepos)
	mux.HandleFunc("POST /api/v1/repos", a.handleCreateRepo)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}", a.handleGetRepo)
	mux.HandleFunc("PATCH /api/v1/repos/{owner}/{repo}", a.handlePatchRepo)
	mux.HandleFunc("DELETE /api/v1/repos/{owner}/{repo}", a.handleDeleteRepo)
	mux.HandleFunc("POST /api/v1/repos/{owner}/{repo}/connections", a.handleAddRepoConnection)
	mux.HandleFunc("DELETE /api/v1/repos/{owner}/{repo}/connections/{storage}", a.handleRemoveRepoConnection)
	mux.HandleFunc("POST /api/v1/repos/{owner}/{repo}/connections/{storage}/sync", a.handleRetryRepoConnection)

	// Refs
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/branches", a.handleRepoBranches)
	mux.HandleFunc("DELETE /api/v1/repos/{owner}/{repo}/branches/{name...}", a.handleRepoDeleteBranch)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/tags", a.handleRepoTags)
	mux.HandleFunc("DELETE /api/v1/repos/{owner}/{repo}/tags/{name...}", a.handleRepoDeleteTag)

	// Browse (flat cloud index + single file, or durable local mirror)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/tree", a.handleRepoTree)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/blob", a.handleRepoBlob)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/raw", a.handleRepoRaw)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/commits", a.handleRepoCommits)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/commits/{sha}", a.handleRepoCommitDetail)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/commits/{sha}/diff", a.handleRepoCommitDiff)
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/archive", a.handleRepoArchive)

	// Snapshots and maintenance
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/snapshots", a.handleRepoSnapshots)
	mux.HandleFunc("POST /api/v1/repos/{owner}/{repo}/snapshots/{generation}/restore", a.handleRestoreSnapshot)
	mux.HandleFunc("POST /api/v1/repos/{owner}/{repo}/gc", a.handleRepoGC)

	// System, jobs, events
	mux.HandleFunc("GET /api/v1/system/status", a.handleSystemStatus)
	mux.HandleFunc("POST /api/v1/system/cache/rebuild", a.handleCacheRebuild)
	mux.HandleFunc("GET /api/v1/jobs/{id}", a.handleGetJob)
	mux.HandleFunc("GET /api/v1/events", a.handleEvents)
}
