package server

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/HinaChono/GitOL/web"
)

func testUIFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":              {Data: []byte(`<!doctype html><html><body><div id="root"></div><script type="module" src="/ui/assets/index-abc123.js"></script></body></html>`)},
		"assets/index-abc123.js":  {Data: []byte(`console.log("gitol")`)},
		"assets/index-abc123.css": {Data: []byte(`body{background:#fff}`)},
		"favicon.svg":             {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
		"robots.txt":              {Data: []byte("User-agent: *\nDisallow: /\n")},
	}
}

func TestUIHandlerServesIndexAndSPAFallback(t *testing.T) {
	h := newUIHandler(testUIFS())
	for _, target := range []string{"/ui/", "/ui", "/ui/repos/home/admin/demo", "/ui/repos/home/admin/my.repo", "/ui/storages"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", target, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("%s: content-type = %q, want text/html", target, ct)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Fatalf("%s: CSP = %q", target, csp)
		}
		if !strings.Contains(rec.Body.String(), `<div id="root">`) {
			t.Fatalf("%s: body does not contain SPA root", target)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
			t.Fatalf("%s: cache-control = %q, want no-cache", target, cc)
		}
	}
}

func TestUIHandlerServesHashedAssetsWithImmutableCache(t *testing.T) {
	h := newUIHandler(testUIFS())
	req := httptest.NewRequest(http.MethodGet, "/ui/assets/index-abc123.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Fatalf("content-type = %q, want text/javascript", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") || !strings.Contains(cc, "max-age=31536000") {
		t.Fatalf("cache-control = %q", cc)
	}
	if got := rec.Body.String(); got != `console.log("gitol")` {
		t.Fatalf("body = %q", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp != "" {
		t.Fatalf("unexpected CSP on static asset: %q", csp)
	}

	cssReq := httptest.NewRequest(http.MethodGet, "/ui/assets/index-abc123.css", nil)
	cssRec := httptest.NewRecorder()
	h.ServeHTTP(cssRec, cssReq)
	if cssRec.Code != http.StatusOK || !strings.HasPrefix(cssRec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("css: status=%d content-type=%q", cssRec.Code, cssRec.Header().Get("Content-Type"))
	}
}

func TestUIHandlerMissingAssetsAndTraversal(t *testing.T) {
	h := newUIHandler(testUIFS())
	// Missing hashed bundle files are 404. Other missing paths fall back to the
	// SPA shell (client routes such as repository names ending in .json/.js).
	req := httptest.NewRequest(http.MethodGet, "/ui/assets/missing.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/ui/assets/missing.js: status = %d, want 404", rec.Code)
	}
	for _, target := range []string{
		"/ui/missing.css", "/ui/repos/dav/alice/demo.json", "/ui/repos/dav/alice/app.js",
		"/ui/repos/dav/alice/notes.txt", "/ui/repos/dav/alice/page.html", "/ui/repos/dav/alice/data.map",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<div id="root">`) {
			t.Fatalf("%s: status=%d body=%q, want SPA fallback", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "root:") {
			t.Fatalf("%s: leaked file content", target)
		}
	}
	// Traversal attempts must never escape the embedded FS. They either 404 or
	// fall back to the SPA shell, but never expose files outside dist/.
	for _, target := range []string{"/ui/../../etc/passwd", "/ui/%2e%2e/%2e%2e/etc/passwd", "/ui/assets/../../../etc/passwd"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		body := rec.Body.String()
		if strings.Contains(body, "root:") {
			t.Fatalf("%s: leaked file content", target)
		}
		if rec.Code != http.StatusNotFound && !(rec.Code == http.StatusOK && strings.Contains(body, `<div id="root">`)) {
			t.Fatalf("%s: unexpected status %d body %q", target, rec.Code, body)
		}
	}
	req = httptest.NewRequest(http.MethodPost, "/ui/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /ui/: status = %d, want 405", rec.Code)
	}
}

func TestUIHandlerWithoutBuildReturns503(t *testing.T) {
	h := newUIHandler(fstest.MapFS{".gitkeep": {Data: []byte{}}})
	req := httptest.NewRequest(http.MethodGet, "/ui/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "not bundled") {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestUIHandlerHeadRequest(t *testing.T) {
	h := newUIHandler(testUIFS())
	req := httptest.NewRequest(http.MethodHead, "/ui/assets/index-abc123.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD asset: status = %d, want 200", rec.Code)
	}
}

func TestEmbeddedAssetsFS(t *testing.T) {
	// The embedded dist directory must always contain at least .gitkeep so the binary compiles.
	entries, err := fs.ReadDir(web.Assets(), ".")
	if err != nil {
		t.Fatalf("read embedded dist: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("embedded dist is empty")
	}
}
