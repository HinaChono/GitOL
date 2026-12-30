package server_test

import (
	"context"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/storage/webdav"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/server"
)

func TestAPIStorageRootValidationErrors(t *testing.T) {
	ctx := context.Background()
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, false)
	c := loginSession(t, f, testAdminPW)

	// Duplicate connection to the same root as the fixture storage "dav".
	res := c.do("POST", "/api/v1/storages", map[string]any{
		"id": "dup", "type": "webdav", "url": f.srv.URL, "mode": "attach",
	}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "storage_root_exists" {
		t.Fatalf("duplicate root add => %d %s", res.Status, res.Body)
	}

	// Storage root with an incomplete .gitol collection (no manifest).
	srvInc := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true})
	defer srvInc.Close()
	rawInc, err := webdav.New(webdav.Config{URL: srvInc.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := rawInc.MkdirExclusive(ctx, ".gitol"); err != nil {
		t.Fatalf("MkdirExclusive(.gitol): %v", err)
	}
	res = c.do("POST", "/api/v1/storages", map[string]any{
		"id": "inc", "type": "webdav", "url": srvInc.URL, "mode": "attach",
	}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "storage_incomplete" {
		t.Fatalf("incomplete root attach => %d %s", res.Status, res.Body)
	}

	// Storage root with an invalid manifest.
	srvBad := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true})
	defer srvBad.Close()
	rawBad, err := webdav.New(webdav.Config{URL: srvBad.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawBad.Put(ctx, ".gitol/manifest.json", strings.NewReader("{not-json"), int64(len("{not-json")), nil); err != nil {
		t.Fatalf("write invalid manifest: %v", err)
	}
	res = c.do("POST", "/api/v1/storages", map[string]any{
		"id": "badm", "type": "webdav", "url": srvBad.URL, "mode": "attach",
	}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "storage_invalid" {
		t.Fatalf("invalid manifest attach => %d %s", res.Status, res.Body)
	}

	// Add a fresh second storage, then reject duplicate root via add and PATCH.
	srv2 := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true})
	defer srv2.Close()
	var s2 server.StorageView
	c.mustJSON("POST", "/api/v1/storages", map[string]any{
		"id": "s2", "type": "webdav", "url": srv2.URL, "mode": "initialize", "owner": "bob",
	}, 201, &s2)
	res = c.do("POST", "/api/v1/storages", map[string]any{
		"id": "s2-dup", "type": "webdav", "url": srv2.URL, "mode": "attach",
	}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "storage_root_exists" {
		t.Fatalf("duplicate root second storage => %d %s", res.Status, res.Body)
	}
	res = c.do("PATCH", "/api/v1/storages/s2", map[string]any{"url": f.srv.URL}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "storage_root_exists" {
		t.Fatalf("patch onto existing root => %d %s", res.Status, res.Body)
	}
	// Failed PATCH must leave the original connection untouched.
	var after server.StorageView
	c.mustJSON("GET", "/api/v1/storages/s2", nil, 200, &after)
	if after.Config["url"] != strings.TrimRight(srv2.URL, "/") {
		t.Fatalf("s2 changed after rejected PATCH: %+v", after)
	}
	// Same URL with a normalized difference (trailing slash / default port style)
	// is still the same root.
	res = c.do("POST", "/api/v1/storages", map[string]any{
		"id": "dup-slash", "type": "webdav", "url": srv2.URL + "/", "mode": "attach",
	}, nil)
	if res.Status != 409 || apiErrorCode(t, res) != "storage_root_exists" {
		t.Fatalf("duplicate normalized root => %d %s", res.Status, res.Body)
	}
}
