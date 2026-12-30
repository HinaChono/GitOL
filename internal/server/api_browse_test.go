package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/server"
)

func TestAPIBrowseRefsSnapshotsJobsSystemPATAndSSE(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, false)
	c := loginSession(t, f, testAdminPW)
	ctx := context.Background()

	// Seed a repository via real git push.
	f.createRepo("web", "sha1")
	url := f.cloneURL("web", f.rwPAT)
	w := filepath.Join(f.base, "webwork")
	f.mustGit(f.base, "clone", "-q", url, w)
	f.mustGit(w, "config", "user.name", "Tester")
	f.mustGit(w, "config", "user.email", "tester@example.test")
	os.MkdirAll(filepath.Join(w, "dir"), 0o755)
	os.WriteFile(filepath.Join(w, "README.md"), []byte("# Web\n\nHello\n"), 0o644)
	os.WriteFile(filepath.Join(w, "dir", "file.txt"), []byte("hello world\n"), 0o644)
	os.WriteFile(filepath.Join(w, "dir", "中文.txt"), []byte("你好\n"), 0o644)
	os.WriteFile(filepath.Join(w, "page.html"), []byte("<script>alert(1)</script>"), 0o644)
	os.WriteFile(filepath.Join(w, "pic.png"), []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01}, 0o644)
	f.mustGit(w, "add", ".")
	f.mustGit(w, "commit", "-q", "-m", "first commit")
	c1 := f.mustGit(w, "rev-parse", "HEAD")
	f.mustGit(w, "tag", "-a", "v1", "-m", "release v1")
	f.mustGit(w, "checkout", "-q", "-b", "feature/x")
	writeRepoFile(t, w, "feature.txt", "feature\n")
	f.mustGit(w, "add", ".")
	f.mustGit(w, "commit", "-q", "-m", "feature commit")
	f.mustGit(w, "checkout", "-q", "main")
	writeRepoFile(t, w, "README.md", "# Web v2\n\nHello\n")
	f.mustGit(w, "add", ".")
	f.mustGit(w, "commit", "-q", "-m", "second commit\n\nbody text")
	c2 := f.mustGit(w, "rev-parse", "HEAD")
	if out, errOut, err := f.git(w, "push", "origin", "main", "feature/x"); err != nil {
		t.Fatalf("seed push: %v %s %s", err, out, errOut)
	}
	if out, errOut, err := f.git(w, "push", "origin", "v1"); err != nil {
		t.Fatalf("seed tag push: %v %s %s", err, out, errOut)
	}
	base := "/api/v1/repos/alice/web"

	// Tree (root)
	var tree struct {
		Ref    string `json:"ref"`
		Path   string `json:"path"`
		Empty  bool   `json:"empty"`
		Commit *struct {
			SHA     string `json:"sha"`
			Subject string `json:"subject"`
		} `json:"commit"`
		Entries []struct {
			Name string `json:"name"`
			Path string `json:"path"`
			Type string `json:"type"`
			OID  string `json:"oid"`
		} `json:"entries"`
		Readme *struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"readme"`
	}
	c.mustJSON("GET", base+"/tree?ref=main", nil, 200, &tree)
	if tree.Empty || tree.Ref != "main" || tree.Commit == nil || tree.Commit.SHA != c2 || tree.Commit.Subject != "second commit" {
		t.Fatalf("tree = %+v", tree)
	}
	names := []string{}
	for _, e := range tree.Entries {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "dir,page.html,pic.png,README.md" {
		t.Fatalf("tree entries = %v", names)
	}
	if tree.Readme == nil || tree.Readme.Name != "README.md" || tree.Readme.Path != "README.md" {
		t.Fatalf("readme = %+v", tree.Readme)
	}
	// Default ref when omitted.
	c.mustJSON("GET", base+"/tree", nil, 200, &tree)
	if tree.Ref != "main" {
		t.Fatalf("default ref = %q", tree.Ref)
	}
	// Tree of directory
	c.mustJSON("GET", base+"/tree?ref=main&path=dir", nil, 200, &tree)
	if tree.Path != "dir" || len(tree.Entries) != 2 {
		t.Fatalf("dir tree = %+v", tree)
	}
	// Tree on a file => 400 not_a_directory
	res := c.do("GET", base+"/tree?ref=main&path=dir/file.txt", nil, nil)
	if res.Status != 400 || apiErrorCode(t, res) != "not_a_directory" {
		t.Fatalf("tree on file => %d %s", res.Status, res.Body)
	}
	// Missing ref/path/traversal => 404
	for _, q := range []string{"?ref=no-such-ref", "?ref=main&path=missing", "?ref=main&path=../etc"} {
		res = c.do("GET", base+"/tree"+q, nil, nil)
		if res.Status != 404 {
			t.Fatalf("tree %s => %d %s", q, res.Status, res.Body)
		}
	}

	// Blob
	var blob struct {
		Path        string `json:"path"`
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		Binary      bool   `json:"binary"`
		Truncated   bool   `json:"truncated"`
		Content     string `json:"content"`
		DownloadURL string `json:"download_url"`
	}
	c.mustJSON("GET", base+"/blob?ref=main&path=README.md", nil, 200, &blob)
	if blob.Content != "# Web v2\n\nHello\n" || blob.Binary || blob.Size == 0 || !strings.Contains(blob.DownloadURL, "/raw?") {
		t.Fatalf("blob README = %+v", blob)
	}
	c.mustJSON("GET", base+"/blob?ref=feature/x&path=dir/%E4%B8%AD%E6%96%87.txt", nil, 200, &blob)
	if blob.Content != "你好\n" || blob.Name != "中文.txt" {
		t.Fatalf("blob unicode = %+v", blob)
	}
	blob = struct {
		Path        string `json:"path"`
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		Binary      bool   `json:"binary"`
		Truncated   bool   `json:"truncated"`
		Content     string `json:"content"`
		DownloadURL string `json:"download_url"`
	}{}
	c.mustJSON("GET", base+"/blob?ref=main&path=pic.png", nil, 200, &blob)
	if !blob.Binary || blob.Content != "" || blob.Size != 10 {
		t.Fatalf("blob binary = %+v", blob)
	}
	res = c.do("GET", base+"/blob?ref=main&path=dir", nil, nil)
	if res.Status != 400 || apiErrorCode(t, res) != "not_a_file" {
		t.Fatalf("blob dir => %d %s", res.Status, res.Body)
	}
	res = c.do("GET", base+"/blob?ref=main&path=nope.txt", nil, nil)
	if res.Status != 404 {
		t.Fatalf("blob missing => %d %s", res.Status, res.Body)
	}
	res = c.do("GET", base+"/blob?ref=main", nil, nil)
	if res.Status != 400 {
		t.Fatalf("blob no path => %d %s", res.Status, res.Body)
	}

	// Raw safety headers and content
	res = c.do("GET", base+"/raw?ref=main&path=README.md", nil, nil)
	if res.Status != 200 || string(res.Body) != "# Web v2\n\nHello\n" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "inline") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("raw README => %d ct=%q cd=%q body=%q", res.Status, res.Header.Get("Content-Type"), res.Header.Get("Content-Disposition"), res.Body)
	}
	res = c.do("GET", base+"/raw?ref=main&path=page.html", nil, nil)
	if res.Status != 200 || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") || strings.Contains(res.Header.Get("Content-Type"), "html") {
		t.Fatalf("raw HTML headers => %d ct=%q cd=%q", res.Status, res.Header.Get("Content-Type"), res.Header.Get("Content-Disposition"))
	}
	res = c.do("GET", base+"/raw?ref=main&path=pic.png", nil, nil)
	if res.Status != 200 || res.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "inline") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("raw PNG headers => %d ct=%q cd=%q csp=%q", res.Status, res.Header.Get("Content-Type"), res.Header.Get("Content-Disposition"), res.Header.Get("Content-Security-Policy"))
	}
	res = c.do("GET", base+"/raw?ref=main&path=missing.bin", nil, nil)
	if res.Status != 404 {
		t.Fatalf("raw missing => %d %s", res.Status, res.Body)
	}

	// Commits pagination, path filter, invalid limit/cursor
	var page struct {
		Items []struct {
			SHA     string `json:"sha"`
			Subject string `json:"subject"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	c.mustJSON("GET", base+"/commits?ref=main&limit=1", nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].SHA != c2 || page.NextCursor == nil {
		t.Fatalf("commits page1 = %+v", page)
	}
	cursor := *page.NextCursor
	c.mustJSON("GET", base+"/commits?ref=main&limit=1&cursor="+cursor, nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].SHA != c1 || page.NextCursor != nil {
		t.Fatalf("commits page2 = %+v", page)
	}
	c.mustJSON("GET", base+"/commits?ref=main&path=dir/file.txt", nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].SHA != c1 {
		t.Fatalf("commits path filter = %+v", page)
	}
	res = c.do("GET", base+"/commits?limit=abc", nil, nil)
	if res.Status != 400 {
		t.Fatalf("bad limit => %d", res.Status)
	}
	res = c.do("GET", base+"/commits?cursor=!!!", nil, nil)
	if res.Status != 400 || apiErrorCode(t, res) != "invalid_cursor" {
		t.Fatalf("bad cursor => %d %s", res.Status, res.Body)
	}
	// Commit detail + diff
	var detail struct {
		SHA     string   `json:"sha"`
		Subject string   `json:"subject"`
		Body    string   `json:"body"`
		Parents []string `json:"parents"`
	}
	c.mustJSON("GET", base+"/commits/"+c2, nil, 200, &detail)
	if detail.SHA != c2 || detail.Subject != "second commit" || !strings.Contains(detail.Body, "body text") || len(detail.Parents) != 1 || detail.Parents[0] != c1 {
		t.Fatalf("commit detail = %+v", detail)
	}
	var diff struct {
		SHA       string `json:"sha"`
		Patch     string `json:"patch"`
		Truncated bool   `json:"truncated"`
		Files     []struct {
			Path      string `json:"path"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"files"`
	}
	c.mustJSON("GET", base+"/commits/"+c2+"/diff", nil, 200, &diff)
	if diff.SHA != c2 || diff.Truncated || !strings.Contains(diff.Patch, "+# Web v2") || len(diff.Files) != 1 || diff.Files[0].Path != "README.md" || diff.Files[0].Additions != 1 || diff.Files[0].Deletions != 1 {
		t.Fatalf("commit diff = %+v", diff)
	}
	res = c.do("GET", base+"/commits/deadbeef", nil, nil)
	if res.Status != 404 {
		t.Fatalf("missing commit detail => %d %s", res.Status, res.Body)
	}

	// Archives
	res = c.do("GET", base+"/archive?ref=main&format=zip", nil, nil)
	if res.Status != 200 || res.Header.Get("Content-Type") != "application/zip" || !bytes.HasPrefix(res.Body, []byte("PK")) {
		t.Fatalf("zip archive => %d ct=%q prefix=%q", res.Status, res.Header.Get("Content-Type"), res.Body[:min(len(res.Body), 4)])
	}
	res = c.do("GET", base+"/archive?ref=main&format=tar.gz", nil, nil)
	if res.Status != 200 || res.Header.Get("Content-Type") != "application/gzip" || len(res.Body) < 2 || res.Body[0] != 0x1f || res.Body[1] != 0x8b {
		t.Fatalf("tgz archive => %d ct=%q", res.Status, res.Header.Get("Content-Type"))
	}
	res = c.do("GET", base+"/archive?ref=main&format=rar", nil, nil)
	if res.Status != 400 {
		t.Fatalf("bad archive format => %d", res.Status)
	}

	// Branches and tags
	var branches struct {
		DefaultBranch string `json:"default_branch"`
		Items         []struct {
			Name      string `json:"name"`
			Commit    string `json:"commit"`
			IsDefault bool   `json:"is_default"`
		} `json:"items"`
	}
	c.mustJSON("GET", base+"/branches", nil, 200, &branches)
	if branches.DefaultBranch != "main" || len(branches.Items) != 2 || branches.Items[0].Name != "feature/x" || !branches.Items[1].IsDefault || branches.Items[1].Commit != c2 {
		t.Fatalf("branches = %+v", branches)
	}
	var tags struct {
		Items []struct {
			Name      string `json:"name"`
			Commit    string `json:"commit"`
			Annotated bool   `json:"annotated"`
			TagOID    string `json:"tag_oid"`
		} `json:"items"`
	}
	c.mustJSON("GET", base+"/tags", nil, 200, &tags)
	if len(tags.Items) != 1 || tags.Items[0].Name != "v1" || !tags.Items[0].Annotated || tags.Items[0].Commit != c1 || tags.Items[0].TagOID == "" {
		t.Fatalf("tags = %+v", tags)
	}

	// Snapshots before deleting refs
	var snaps struct {
		Items []struct {
			Generation int    `json:"generation"`
			Snapshot   string `json:"snapshot"`
			Reason     string `json:"reason"`
		} `json:"items"`
		CurrentGeneration int `json:"current_generation"`
		Retention         struct {
			KeepSnapshots int `json:"keep_snapshots"`
			KeepDays      int `json:"keep_days"`
		} `json:"retention"`
	}
	c.mustJSON("GET", base+"/snapshots", nil, 200, &snaps)
	if len(snaps.Items) < 2 || snaps.CurrentGeneration < 2 || snaps.Retention.KeepSnapshots != 100 || snaps.Retention.KeepDays != 7 {
		t.Fatalf("snapshots before deletes = %+v", snaps)
	}
	if len(snaps.Items) > 1 && snaps.Items[0].Generation <= snaps.Items[1].Generation {
		t.Fatalf("snapshots not newest-first: %+v", snaps.Items)
	}
	restoreGen := snaps.CurrentGeneration
	if restoreGen > snaps.Items[0].Generation {
		restoreGen = snaps.Items[0].Generation
	}

	// Delete branch / tag via API (web snapshot revisions)
	var afterDel server.RepoDetail
	c.mustJSON("DELETE", base+"/branches/feature/x", nil, 200, &afterDel)
	c.mustJSON("GET", base+"/branches", nil, 200, &branches)
	if len(branches.Items) != 1 || branches.Items[0].Name != "main" {
		t.Fatalf("branches after delete = %+v", branches)
	}
	res = c.do("DELETE", base+"/branches/main", nil, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "default_branch_protected" {
		t.Fatalf("delete default branch API => %d %s", res.Status, res.Body)
	}
	res = c.do("DELETE", base+"/branches/nope", nil, nil)
	if res.Status != 404 || apiErrorCode(t, res) != "ref_not_found" {
		t.Fatalf("delete missing branch => %d %s", res.Status, res.Body)
	}
	c.mustJSON("DELETE", base+"/tags/v1", nil, 200, &afterDel)
	c.mustJSON("GET", base+"/tags", nil, 200, &tags)
	if len(tags.Items) != 0 {
		t.Fatalf("tags after delete = %+v", tags.Items)
	}
	res = c.do("DELETE", base+"/tags/nope", nil, nil)
	if res.Status != 404 {
		t.Fatalf("delete missing tag => %d", res.Status)
	}

	// Snapshots now include web snapshots; list only kept chain.
	c.mustJSON("GET", base+"/snapshots", nil, 200, &snaps)
	if snaps.CurrentGeneration != snaps.Items[0].Generation || len(snaps.Items) < 4 {
		t.Fatalf("snapshots after deletes = %+v", snaps)
	}
	reasons := map[string]bool{}
	for _, it := range snaps.Items {
		reasons[it.Reason] = true
	}
	if !reasons["push"] || !reasons["web"] {
		t.Fatalf("snapshot reasons = %v", reasons)
	}

	// Restore the retained revision taken after the tag push (had feature/x, tag v1 and main at c2).
	var restored server.RepoDetail
	c.mustJSON("POST", fmt.Sprintf("%s/snapshots/%d/restore", base, restoreGen), nil, 200, &restored)
	c.mustJSON("GET", base+"/branches", nil, 200, &branches)
	if len(branches.Items) != 2 {
		t.Fatalf("branches after restore = %+v", branches)
	}
	c.mustJSON("GET", base+"/tags", nil, 200, &tags)
	if len(tags.Items) != 1 || tags.Items[0].Name != "v1" {
		t.Fatalf("tags after restore = %+v", tags)
	}
	c.mustJSON("GET", base+"/blob?ref=main&path=README.md", nil, 200, &blob)
	if blob.Content != "# Web v2\n\nHello\n" {
		t.Fatalf("README after restore = %q", blob.Content)
	}
	res = c.do("POST", base+"/snapshots/0/restore", nil, nil)
	if res.Status != 400 {
		t.Fatalf("restore gen0 => %d", res.Status)
	}
	res = c.do("POST", base+"/snapshots/99/restore", nil, nil)
	if res.Status != 404 || apiErrorCode(t, res) != "snapshot_not_found" {
		t.Fatalf("restore gen99 => %d %s", res.Status, res.Body)
	}

	// GC job
	res = c.do("POST", base+"/gc", nil, nil)
	if res.Status != 202 {
		t.Fatalf("gc submit => %d %s", res.Status, res.Body)
	}
	var job server.Job
	decodeBody(t, res, &job)
	if job.ID == "" || job.Type != "gc" {
		t.Fatalf("gc job = %+v", job)
	}
	waitJob(t, c, job.ID, "succeeded", 5*time.Second)

	// Empty repo browsing endpoints
	var emptyRepo server.RepoDetail
	c.mustJSON("POST", "/api/v1/repos", map[string]any{"storage": "dav", "owner": "alice", "name": "emptyrepo"}, 201, &emptyRepo)
	ebase := "/api/v1/repos/alice/emptyrepo"
	c.mustJSON("GET", ebase+"/tree", nil, 200, &tree)
	if !tree.Empty || tree.Commit != nil || len(tree.Entries) != 0 || tree.Ref != "main" {
		t.Fatalf("empty tree = %+v", tree)
	}
	var emptyCommits struct {
		Items []any `json:"items"`
	}
	c.mustJSON("GET", ebase+"/commits", nil, 200, &emptyCommits)
	if len(emptyCommits.Items) != 0 {
		t.Fatalf("empty commits = %+v", emptyCommits)
	}
	c.mustJSON("GET", ebase+"/branches", nil, 200, &branches)
	if len(branches.Items) != 0 || branches.DefaultBranch != "main" {
		t.Fatalf("empty branches = %+v", branches)
	}
	c.mustJSON("GET", ebase+"/tags", nil, 200, &tags)
	if len(tags.Items) != 0 {
		t.Fatalf("empty tags = %+v", tags)
	}
	c.mustJSON("GET", ebase+"/snapshots", nil, 200, &snaps)
	if len(snaps.Items) != 0 || snaps.CurrentGeneration != 0 {
		t.Fatalf("empty snapshots = %+v", snaps)
	}
	for _, p := range []string{"/blob?ref=main&path=x", "/raw?ref=main&path=x", "/archive?ref=main"} {
		res = c.do("GET", ebase+p, nil, nil)
		if res.Status != 404 {
			t.Fatalf("empty %s => %d %s", p, res.Status, res.Body)
		}
	}

	// PAT scope enforcement on repo routes
	res = patRequest(t, f.http.URL, "GET", base+"/tree?ref=main", f.roPAT, nil)
	if res.Status != 200 {
		t.Fatalf("read PAT tree => %d %s", res.Status, res.Body)
	}
	res = patRequest(t, f.http.URL, "POST", "/api/v1/repos", f.roPAT, map[string]any{"storage": "dav", "owner": "alice", "name": "patro"})
	if res.Status != 403 || apiErrorCode(t, res) != "insufficient_scope" {
		t.Fatalf("read PAT create => %d %s", res.Status, res.Body)
	}
	res = patRequest(t, f.http.URL, "POST", "/api/v1/repos", f.rwPAT, map[string]any{"storage": "dav", "owner": "alice", "name": "patrepo"})
	if res.Status != 201 {
		t.Fatalf("write PAT create => %d %s", res.Status, res.Body)
	}
	res = patRequest(t, f.http.URL, "PATCH", "/api/v1/repos/alice/patrepo", f.roPAT, map[string]any{"description": "x"})
	if res.Status != 403 {
		t.Fatalf("read PAT patch => %d %s", res.Status, res.Body)
	}
	res = patRequest(t, f.http.URL, "PATCH", "/api/v1/repos/alice/patrepo", f.rwPAT, map[string]any{"description": "by pat"})
	if res.Status != 200 {
		t.Fatalf("write PAT patch => %d %s", res.Status, res.Body)
	}

	// Cache rebuild job + ensure browsing still works afterwards
	res = c.do("POST", "/api/v1/system/cache/rebuild", nil, nil)
	if res.Status != 202 {
		t.Fatalf("cache rebuild submit => %d %s", res.Status, res.Body)
	}
	decodeBody(t, res, &job)
	waitJob(t, c, job.ID, "succeeded", 5*time.Second)
	if f.app.CacheLayout().UsedBytes() != 0 {
		t.Fatalf("cache not empty after rebuild: %d", f.app.CacheLayout().UsedBytes())
	}
	c.mustJSON("GET", base+"/tree?ref=main", nil, 200, &tree)
	if tree.Commit == nil || tree.Commit.SHA == "" {
		t.Fatalf("browse after cache rebuild failed: %+v", tree)
	}

	// System status
	var status struct {
		Version    string               `json:"version"`
		GitVersion string               `json:"git_version"`
		GoVersion  string               `json:"go_version"`
		PublicURL  string               `json:"public_url"`
		Storages   []server.StorageView `json:"storages"`
		Jobs       []server.Job         `json:"jobs"`
		Incomplete []string             `json:"incomplete"`
		Cache      struct {
			MaxBytes  int64 `json:"max_bytes"`
			UsedBytes int64 `json:"used_bytes"`
		} `json:"cache"`
		Crypto struct {
			RequirePQ     bool     `json:"require_pq"`
			MinTLSVersion string   `json:"min_tls_version"`
			Curves        []string `json:"curves"`
			Policy        string   `json:"policy"`
			Warnings      []string `json:"warnings"`
		} `json:"crypto"`
	}
	c.mustJSON("GET", "/api/v1/system/status", nil, 200, &status)
	if status.Version == "" || status.GitVersion == "" || status.PublicURL != "http://example.test" || len(status.Storages) != 1 {
		t.Fatalf("system status = %+v", status)
	}
	if !status.Crypto.RequirePQ || status.Crypto.MinTLSVersion != "TLS 1.3" || len(status.Crypto.Curves) != 1 || status.Crypto.Curves[0] != "X25519MLKEM768" || !strings.Contains(status.Crypto.Policy, "post-quantum") {
		t.Fatalf("system crypto = %+v", status.Crypto)
	}
	if status.Cache.MaxBytes != 1<<30 || status.Cache.UsedBytes < 0 {
		t.Fatalf("system cache = %+v", status.Cache)
	}
	// Unauthenticated system/jobs/events => 401
	for _, p := range []string{"/api/v1/system/status", "/api/v1/jobs/x", "/api/v1/events"} {
		res = rawJSON(t, "GET", f.http.URL+p, nil, nil)
		if res.Status != 401 {
			t.Fatalf("unauth %s => %d", p, res.Status)
		}
	}
	res = c.do("GET", "/api/v1/jobs/job_missing", nil, nil)
	if res.Status != 404 || apiErrorCode(t, res) != "job_not_found" {
		t.Fatalf("missing job => %d %s", res.Status, res.Body)
	}

	// SSE event stream receives repo.changed when we trigger a mutation.
	sseCtx, sseCancel := context.WithTimeout(ctx, 5*time.Second)
	defer sseCancel()
	req, _ := http.NewRequestWithContext(sseCtx, "GET", f.http.URL+"/api/v1/events", nil)
	req.Header.Set("Cookie", c.cookie.Name+"="+c.cookie.Value)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("SSE connect: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE headers => %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	reader := bufio.NewReader(resp.Body)
	// initial retry line
	line, _ := reader.ReadString('\n')
	if !strings.HasPrefix(line, "retry:") {
		t.Fatalf("SSE first line = %q", line)
	}
	// Trigger an event.
	c.mustJSON("PATCH", base, map[string]any{"description": "sse test"}, 200, nil)
	found := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		l, rerr := reader.ReadString('\n')
		if rerr != nil {
			break
		}
		if strings.HasPrefix(l, "data: ") && strings.Contains(l, `"type":"repo.changed"`) && strings.Contains(l, `"name":"web"`) && strings.Contains(l, `"action":"updated"`) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("SSE repo.changed event not received")
	}
}

func waitJob(t *testing.T, c *sessionClient, id, wantStatus string, timeout time.Duration) server.Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var job server.Job
	for time.Now().Before(deadline) {
		c.mustJSON("GET", "/api/v1/jobs/"+id, nil, 200, &job)
		if job.Status == wantStatus {
			return job
		}
		if job.Status == "failed" && wantStatus != "failed" {
			t.Fatalf("job %s failed: %s", id, job.Error)
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach %s in %v (last=%+v)", id, wantStatus, timeout, job)
	return job
}

var _ = json.Marshal
var _ = io.Discard
