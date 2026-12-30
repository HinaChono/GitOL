package server

import (
	"bytes"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/web"
)

// uiCSP is the Content-Security-Policy applied to HTML responses of the embedded
// single-page web interface. Scripts are restricted to same-origin bundles; inline
// styles remain allowed because React writes style attributes at runtime.
const uiCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

var uiContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".txt":   "text/plain; charset=utf-8",
	".map":   "application/json; charset=utf-8",
}

func uiTypeForExt(ext string) string {
	if ct, ok := uiContentTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// uiDispatch routes embedded web interface requests before the API/Git mux and
// is wrapped by App.wrapMiddleware. It lives outside http.ServeMux because the
// catch-all "/ui/" subtree pattern would conflict with Git's
// "/{owner}/{repo}/..." patterns (owners named "ui" are reserved, see format).
func uiDispatch(next http.Handler) http.Handler {
	ui := newUIHandler(web.Assets())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == "/":
			http.Redirect(w, r, "/ui/", http.StatusFound)
		case p == "/favicon.ico":
			http.Redirect(w, r, "/ui/favicon.svg", http.StatusFound)
		case p == "/ui":
			http.Redirect(w, r, "/ui/", http.StatusFound)
		case strings.HasPrefix(p, "/ui/"):
			ui.ServeHTTP(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func newUIHandler(assets fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, "/ui/")
		rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
		if rel == "" || rel == "." || strings.HasSuffix(r.URL.Path, "/") {
			serveUIIndex(w, r, assets)
			return
		}
		if info, err := fs.Stat(assets, rel); err == nil && !info.IsDir() {
			data, readErr := fs.ReadFile(assets, rel)
			if readErr == nil {
				ext := strings.ToLower(path.Ext(rel))
				w.Header().Set("Content-Type", uiTypeForExt(ext))
				switch {
				case strings.HasPrefix(rel, "assets/"):
					// Vite emits content-hashed file names under assets/.
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				case ext == ".html":
					w.Header().Set("Cache-Control", "no-cache")
					w.Header().Set("Content-Security-Policy", uiCSP)
				default:
					w.Header().Set("Cache-Control", "public, max-age=3600")
				}
				http.ServeContent(w, r, path.Base(rel), time.Time{}, bytes.NewReader(data))
				return
			}
		}
		// Missing hashed bundle files are real 404s. Every other path falls back to
		// the SPA shell so client routes whose last segment looks like a static file
		// (for example repository names "app.js" or "data.json") still load.
		if strings.HasPrefix(rel, "assets/") {
			http.NotFound(w, r)
			return
		}
		serveUIIndex(w, r, assets)
	})
}

func serveUIIndex(w http.ResponseWriter, r *http.Request, assets fs.FS) {
	data, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("GitOL web interface is not bundled into this binary. Build it with `make web-build` or use an official release binary.\n"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Content-Security-Policy", uiCSP)
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(data))
}
