package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
)

func TestUIRoutesWiredOnApp(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{}, false)
	h := f.app.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/ui/" {
		t.Fatalf("GET /: status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	for _, target := range []string{"/ui/", "/ui/repos/dav/alice/demo", "/ui/system"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		// When the binary is built without the web bundle (e.g. plain `go test` on a
		// fresh checkout), the UI handler reports 503 instead of failing the build.
		if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: status=%d", target, rec.Code)
		}
		if rec.Code == http.StatusOK {
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("%s: content-type=%q", target, rec.Header().Get("Content-Type"))
			}
			if rec.Header().Get("Content-Security-Policy") == "" {
				t.Fatalf("%s: missing CSP", target)
			}
		}
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET /healthz: status=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
