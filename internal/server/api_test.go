package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/server"
)

type httpResult struct {
	Status  int
	Body    []byte
	Header  http.Header
	Cookies []*http.Cookie
}

func rawJSON(t *testing.T, method, url string, body any, headers map[string]string) httpResult {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		switch v := body.(type) {
		case []byte:
			rdr = bytes.NewReader(v)
		case string:
			rdr = strings.NewReader(v)
		default:
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return httpResult{Status: resp.StatusCode, Body: b, Header: resp.Header, Cookies: resp.Cookies()}
}

func decodeBody(t *testing.T, res httpResult, dst any) {
	t.Helper()
	if err := json.Unmarshal(res.Body, dst); err != nil {
		t.Fatalf("decode response %q: %v", res.Body, err)
	}
}

type sessionClient struct {
	t      *testing.T
	base   string
	cookie *http.Cookie
	csrf   string
}

func loginRaw(t *testing.T, base, password string, headers map[string]string) httpResult {
	t.Helper()
	return rawJSON(t, "POST", base+"/api/v1/auth/login", map[string]any{"password": password}, headers)
}

func loginSession(t *testing.T, f *gitFixture, password string) *sessionClient {
	t.Helper()
	res := loginRaw(t, f.http.URL, password, nil)
	if res.Status != 200 {
		t.Fatalf("login failed: %d %s", res.Status, res.Body)
	}
	var body struct {
		CSRF string `json:"csrf_token"`
	}
	decodeBody(t, res, &body)
	var cookie *http.Cookie
	for _, c := range res.Cookies {
		if c.Name == "gitol_session" {
			cookie = c
		}
	}
	if cookie == nil || body.CSRF == "" {
		t.Fatalf("login missing cookie or csrf: cookie=%v csrf=%q", cookie, body.CSRF)
	}
	return &sessionClient{t: t, base: f.http.URL, cookie: cookie, csrf: body.CSRF}
}

func (c *sessionClient) do(method, path string, body any, extra map[string]string) httpResult {
	c.t.Helper()
	h := map[string]string{"Cookie": c.cookie.Name + "=" + c.cookie.Value}
	if method != "GET" && method != "HEAD" && c.csrf != "" {
		h["X-GitOL-CSRF"] = c.csrf
	}
	for k, v := range extra {
		h[k] = v
	}
	return rawJSON(c.t, method, c.base+path, body, h)
}

func (c *sessionClient) mustJSON(method, path string, body any, wantStatus int, dst any) {
	c.t.Helper()
	res := c.do(method, path, body, nil)
	if res.Status != wantStatus {
		c.t.Fatalf("%s %s => %d, want %d; body=%s", method, path, res.Status, wantStatus, res.Body)
	}
	if dst != nil {
		decodeBody(c.t, res, dst)
	}
}

func patRequest(t *testing.T, base, method, path, token string, body any) httpResult {
	t.Helper()
	h := map[string]string{"Authorization": "Bearer " + token}
	return rawJSON(t, method, base+path, body, h)
}

func apiErrorCode(t *testing.T, res httpResult) string {
	t.Helper()
	var eb struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(res.Body, &eb); err != nil {
		t.Fatalf("error body not JSON: %q", res.Body)
	}
	return eb.Error.Code
}

func TestAPIAuthTokensPasswordCSRFAndLogout(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, false)
	base := f.http.URL

	// Unauthenticated me => 401 envelope
	res := rawJSON(t, "GET", base+"/api/v1/auth/me", nil, nil)
	if res.Status != 401 || apiErrorCode(t, res) != "unauthorized" {
		t.Fatalf("me no auth => %d %s", res.Status, res.Body)
	}
	// Wrong password => 401 (one failure, below lockout)
	res = loginRaw(t, base, "wrong-password-000", nil)
	if res.Status != 401 || apiErrorCode(t, res) != "invalid_credentials" {
		t.Fatalf("wrong login => %d %s", res.Status, res.Body)
	}
	// Login with wrong Origin => 403 origin_forbidden
	res = loginRaw(t, base, testAdminPW, map[string]string{"Origin": "https://evil.example"})
	if res.Status != 403 || apiErrorCode(t, res) != "origin_forbidden" {
		t.Fatalf("evil origin login => %d %s", res.Status, res.Body)
	}
	// Login with public_url origin succeeds; cookie attributes checked.
	res = loginRaw(t, base, testAdminPW, map[string]string{"Origin": "http://example.test"})
	if res.Status != 200 {
		t.Fatalf("login => %d %s", res.Status, res.Body)
	}
	var cookie *http.Cookie
	for _, c := range res.Cookies {
		if c.Name == "gitol_session" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
		t.Fatalf("session cookie attrs = %+v", cookie)
	}
	var loginBody struct {
		CSRF string `json:"csrf_token"`
		User struct {
			Name string `json:"name"`
			Role string `json:"role"`
		} `json:"user"`
	}
	decodeBody(t, res, &loginBody)
	if loginBody.CSRF == "" || loginBody.User.Role != "admin" {
		t.Fatalf("login body = %+v", loginBody)
	}
	c := &sessionClient{t: t, base: base, cookie: cookie, csrf: loginBody.CSRF}

	// me with cookie
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	c.mustJSON("GET", "/api/v1/auth/me", nil, 200, &me)
	if me.CSRF != loginBody.CSRF {
		t.Fatalf("me csrf mismatch")
	}

	// CSRF enforcement on cookie mutations
	res = c.do("POST", "/api/v1/tokens", map[string]any{"label": "x", "scopes": []string{"repo:read"}}, map[string]string{"X-GitOL-CSRF": ""})
	if res.Status != 403 || apiErrorCode(t, res) != "csrf_failed" {
		t.Fatalf("missing csrf => %d %s", res.Status, res.Body)
	}
	res = c.do("POST", "/api/v1/tokens", map[string]any{"label": "x", "scopes": []string{"repo:read"}}, map[string]string{"Origin": "https://evil.example"})
	if res.Status != 403 || apiErrorCode(t, res) != "origin_forbidden" {
		t.Fatalf("evil origin mutation => %d %s", res.Status, res.Body)
	}
	res = c.do("POST", "/api/v1/tokens", map[string]any{"label": "x", "scopes": []string{"repo:read"}}, map[string]string{"Origin": "http://example.test"})
	if res.Status != 201 {
		t.Fatalf("token create with valid origin => %d %s", res.Status, res.Body)
	}
	var created struct {
		Token struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"token"`
		Secret string `json:"secret"`
	}
	decodeBody(t, res, &created)
	if !strings.HasPrefix(created.Secret, "gitol_pat_") || created.Token.Label != "x" {
		t.Fatalf("created token = %+v", created)
	}
	// token list never exposes hash or secret
	res = c.do("GET", "/api/v1/tokens", nil, nil)
	if res.Status != 200 || strings.Contains(string(res.Body), created.Secret) || strings.Contains(string(res.Body), `"hash"`) {
		t.Fatalf("token list leaked secret/hash: %s", res.Body)
	}
	// Invalid scope => 400
	res = c.do("POST", "/api/v1/tokens", map[string]any{"label": "bad", "scopes": []string{"admin:all"}}, nil)
	if res.Status != 400 || apiErrorCode(t, res) != "invalid_input" {
		t.Fatalf("bad scope => %d %s", res.Status, res.Body)
	}
	// PAT cannot access admin-only endpoints.
	res = patRequest(t, base, "GET", "/api/v1/storages", created.Secret, nil)
	if res.Status != 403 || apiErrorCode(t, res) != "admin_required" {
		t.Fatalf("PAT admin endpoint => %d %s", res.Status, res.Body)
	}
	res = patRequest(t, base, "GET", "/api/v1/repos", created.Secret, nil)
	if res.Status != 200 {
		t.Fatalf("PAT read repos => %d %s", res.Status, res.Body)
	}

	// Password change: weak rejected, wrong current rejected, valid succeeds and kills sessions.
	c.mustJSON("POST", "/api/v1/auth/password", map[string]any{"current_password": testAdminPW, "new_password": "short"}, 400, nil)
	c.mustJSON("POST", "/api/v1/auth/password", map[string]any{"current_password": "wrong-current-000", "new_password": "new-admin-password-2222"}, 400, nil)
	c.mustJSON("POST", "/api/v1/auth/password", map[string]any{"current_password": testAdminPW, "new_password": "new-admin-password-2222"}, 204, nil)
	// Old session invalid.
	if res := c.do("GET", "/api/v1/auth/me", nil, nil); res.Status != 401 {
		t.Fatalf("old session still valid after password change: %d", res.Status)
	}
	// PAT remains valid after password change.
	if res := patRequest(t, base, "GET", "/api/v1/repos", created.Secret, nil); res.Status != 200 {
		t.Fatalf("PAT invalidated by password change: %d %s", res.Status, res.Body)
	}
	// Old password no longer works, new does.
	if res := loginRaw(t, base, testAdminPW, nil); res.Status != 401 {
		t.Fatalf("old password still works: %d", res.Status)
	}
	c2 := loginSession(t, f, "new-admin-password-2222")
	// Revoke PAT.
	c2.mustJSON("DELETE", "/api/v1/tokens/"+created.Token.ID, nil, 204, nil)
	if res := patRequest(t, base, "GET", "/api/v1/repos", created.Secret, nil); res.Status != 401 {
		t.Fatalf("revoked PAT still valid: %d", res.Status)
	}
	c2.mustJSON("DELETE", "/api/v1/tokens/"+created.Token.ID, nil, 404, nil)
	// Logout invalidates session cookie.
	c2.mustJSON("POST", "/api/v1/auth/logout", nil, 204, nil)
	if res := c2.do("GET", "/api/v1/auth/me", nil, nil); res.Status != 401 {
		t.Fatalf("session valid after logout: %d", res.Status)
	}
}

func TestAPILoginRateLimit(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true}, false)
	base := f.http.URL
	for i := 0; i < 5; i++ {
		res := loginRaw(t, base, "wrong-password-000", nil)
		if res.Status != 401 {
			t.Fatalf("attempt %d => %d %s", i+1, res.Status, res.Body)
		}
	}
	res := loginRaw(t, base, testAdminPW, nil)
	if res.Status != 429 || apiErrorCode(t, res) != "rate_limited" || res.Header.Get("Retry-After") == "" {
		t.Fatalf("6th attempt => %d retry=%q body=%s", res.Status, res.Header.Get("Retry-After"), res.Body)
	}
}

func TestAPIStorageCRUDAndRepoMultiCloudLifecycle(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, false)
	c := loginSession(t, f, testAdminPW)

	// Existing storage has no owner bound and view omits owner.
	res := c.do("GET", "/api/v1/storages", nil, nil)
	if res.Status != 200 || strings.Contains(string(res.Body), `"owner"`) {
		t.Fatalf("storage list must not expose owner: %d %s", res.Status, res.Body)
	}
	var sl struct {
		Items []server.StorageView `json:"items"`
	}
	decodeBody(t, res, &sl)
	if len(sl.Items) != 1 || sl.Items[0].ID != "dav" {
		t.Fatalf("storages = %+v", sl.Items)
	}

	// Add two fresh storages without any owner field.
	srv2 := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true})
	defer srv2.Close()
	srv3 := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true})
	defer srv3.Close()
	var s2, s3 server.StorageView
	c.mustJSON("POST", "/api/v1/storages", map[string]any{"id": "cloud2", "type": "webdav", "url": srv2.URL, "mode": "initialize", "description": "Cloud Two"}, 201, &s2)
	c.mustJSON("POST", "/api/v1/storages", map[string]any{"id": "cloud3", "type": "webdav", "url": srv3.URL, "mode": "initialize"}, 201, &s3)
	if s2.ID != "cloud2" || s3.ID != "cloud3" || s2.Probe.State != "verified" {
		t.Fatalf("added storages = %+v %+v", s2, s3)
	}
	// Update description and test saved probe.
	var patched server.StorageView
	c.mustJSON("PATCH", "/api/v1/storages/cloud2", map[string]any{"description": "Cloud Two Updated"}, 200, &patched)
	if patched.Description != "Cloud Two Updated" {
		t.Fatalf("patched storage = %+v", patched)
	}

	// Create one logical repo connected to two clouds at once.
	var repo server.RepoDetail
	c.mustJSON("POST", "/api/v1/repos", map[string]any{
		"storages": []string{"dav", "cloud2"}, "owner": "alice", "name": "demo", "description": "Demo", "default_branch": "main",
	}, 201, &repo)
	if repo.Owner != "alice" || repo.Name != "demo" || len(repo.Connections) != 2 || repo.SyncStatus != "synced" || repo.Empty != true || repo.CloneURL != "http://example.test/alice/demo.git" {
		t.Fatalf("created repo = %+v", repo)
	}
	if repo.RepoID == "" || len(repo.RepoID) < 8 {
		t.Fatalf("repo_id missing: %+v", repo)
	}
	// Duplicate owner/name rejected.
	res = c.do("POST", "/api/v1/repos", map[string]any{"storages": []string{"cloud3"}, "owner": "alice", "name": "demo"}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "repo_exists" {
		t.Fatalf("duplicate repo => %d %s", res.Status, res.Body)
	}

	// Patch per-repository owner + description; propagates to every cloud state.
	var afterPatch server.RepoDetail
	c.mustJSON("PATCH", "/api/v1/repos/alice/demo", map[string]any{"owner": "team-a", "description": "Updated description"}, 200, &afterPatch)
	if afterPatch.Owner != "team-a" || afterPatch.Description != "Updated description" || !strings.Contains(afterPatch.CloneURL, "/team-a/demo.git") {
		t.Fatalf("patched repo = %+v", afterPatch)
	}
	waitCtx, waitCancel := context.WithTimeout(f.ctx, 10*time.Second)
	if err := f.app.RepoManager().WaitForRepoIdle(waitCtx, repo.RepoID); err != nil {
		waitCancel()
		t.Fatalf("wait synced after owner patch: %v", err)
	}
	waitCancel()
	for _, sid := range []string{"dav", "cloud2"} {
		b, _ := f.app.StorageManager().Backend(sid)
		st, _, err := txn.ReadState(f.ctx, b, "demo")
		if err != nil || st.Owner != "team-a" || st.Description != "Updated description" || st.RepoID != repo.RepoID {
			t.Fatalf("cloud %s state after owner patch = %+v err=%v", sid, st, err)
		}
	}
	// Old owner URL no longer resolves.
	if res := c.do("GET", "/api/v1/repos/alice/demo", nil, nil); res.Status != 404 {
		t.Fatalf("old owner route => %d %s", res.Status, res.Body)
	}

	// Add a third cloud connection: copy current repo to cloud3 in background.
	var added server.RepoDetail
	c.mustJSON("POST", "/api/v1/repos/team-a/demo/connections", map[string]any{"storage": "cloud3"}, 201, &added)
	if len(added.Connections) != 3 {
		t.Fatalf("connections after add = %+v", added.Connections)
	}
	waitCtx, waitCancel = context.WithTimeout(f.ctx, 10*time.Second)
	if err := f.app.RepoManager().WaitForRepoIdle(waitCtx, repo.RepoID); err != nil {
		waitCancel()
		t.Fatalf("wait synced after add connection: %v", err)
	}
	waitCancel()
	b3, _ := f.app.StorageManager().Backend("cloud3")
	st3, _, err := txn.ReadState(f.ctx, b3, "demo")
	if err != nil || st3.RepoID != repo.RepoID || st3.Owner != "team-a" {
		t.Fatalf("cloud3 state = %+v err=%v", st3, err)
	}
	// Adding same cloud again rejected.
	res = c.do("POST", "/api/v1/repos/team-a/demo/connections", map[string]any{"storage": "cloud3"}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "connection_exists" {
		t.Fatalf("duplicate connection => %d %s", res.Status, res.Body)
	}

	// Remove cloud2 connection: deletes its cloud copy but keeps others.
	var removed server.RepoDetail
	c.mustJSON("DELETE", "/api/v1/repos/team-a/demo/connections/cloud2", nil, 200, &removed)
	if len(removed.Connections) != 2 || removed.Connections[0].Storage == "cloud2" || removed.Connections[1].Storage == "cloud2" {
		t.Fatalf("connections after remove = %+v", removed.Connections)
	}
	b2, _ := f.app.StorageManager().Backend("cloud2")
	if _, _, err := txn.ReadState(f.ctx, b2, "demo"); !errors.Is(err, txn.ErrRepoNotFound) {
		t.Fatalf("cloud2 copy still present after remove: %v", err)
	}
	if objs, _ := storage.ListAll(f.ctx, b2, "repos/demo/"); len(objs) != 0 {
		t.Fatalf("cloud2 objects left after remove: %v", objs)
	}
	// Last connection cannot be removed.
	c.mustJSON("DELETE", "/api/v1/repos/team-a/demo/connections/cloud3", nil, 200, &removed)
	res = c.do("DELETE", "/api/v1/repos/team-a/demo/connections/dav", nil, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "last_connection" {
		t.Fatalf("remove last connection => %d %s", res.Status, res.Body)
	}

	// Delete repository: removes remaining cloud copy and local registry entry.
	res = c.do("DELETE", "/api/v1/repos/team-a/demo", nil, nil)
	if res.Status != 400 || apiErrorCode(t, res) != "confirm_required" {
		t.Fatalf("delete without confirm => %d %s", res.Status, res.Body)
	}
	res = c.do("DELETE", "/api/v1/repos/team-a/demo?confirm=team-a%2Fdemo", nil, nil)
	if res.Status != 204 {
		t.Fatalf("delete repo => %d %s", res.Status, res.Body)
	}
	bd, _ := f.app.StorageManager().Backend("dav")
	if _, _, err := txn.ReadState(f.ctx, bd, "demo"); !errors.Is(err, txn.ErrRepoNotFound) {
		t.Fatalf("cloud repo still present after delete: %v", err)
	}
	res = c.do("GET", "/api/v1/repos/team-a/demo", nil, nil)
	if res.Status != 404 {
		t.Fatalf("deleted repo still resolves => %d %s", res.Status, res.Body)
	}
	res = c.do("GET", "/api/v1/repos", nil, nil)
	var list struct {
		Items []server.RepoListItem `json:"items"`
	}
	decodeBody(t, res, &list)
	if len(list.Items) != 0 {
		t.Fatalf("repo list after delete = %+v", list.Items)
	}
}

func TestAPIRepositoryOwnerUniquenessAndDefaultOwner(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true}, false)
	c := loginSession(t, f, testAdminPW)
	var r1, r2 server.RepoDetail
	c.mustJSON("POST", "/api/v1/repos", map[string]any{"storages": []string{"dav"}, "name": "one"}, 201, &r1)
	if r1.Owner != "gitol" { // config.Default().DefaultOwner
		t.Fatalf("default owner = %q", r1.Owner)
	}
	c.mustJSON("POST", "/api/v1/repos", map[string]any{"storages": []string{"dav"}, "owner": "alice", "name": "two"}, 201, &r2)
	// Rename owned "one" to alice (no collision because names differ).
	var renamed server.RepoDetail
	c.mustJSON("PATCH", "/api/v1/repos/gitol/one", map[string]any{"owner": "alice"}, 200, &renamed)
	if renamed.Owner != "alice" {
		t.Fatalf("rename owner = %+v", renamed)
	}
	// Duplicate name on same cloud is rejected by cloud state path uniqueness.
	res := c.do("POST", "/api/v1/repos", map[string]any{"storages": []string{"dav"}, "owner": "other", "name": "two"}, nil)
	if res.Status != 409 {
		t.Fatalf("same name different owner => %d %s", res.Status, res.Body)
	}
}
