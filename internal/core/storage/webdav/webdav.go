// Package webdav implements a thin WebDAV storage.Backend on net/http with
// ETag conditional requests, exclusive MKCOL claims and optional LOCK/UNLOCK.
package webdav

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HinaChono/GitOL/internal/core/storage"
)

type Config struct {
	URL      string
	Username string
	Password string
	CACert   string
}

type Backend struct {
	base         *url.URL
	rootStr      string
	username     string
	password     string
	authSet      bool
	client       *http.Client
	dirs         sync.Map // relative dir key (no trailing slash) -> bool
	propfindBody string
}

// New creates a WebDAV backend rooted at cfg.URL.
func New(cfg Config) (*Backend, error) {
	if strings.TrimSpace(cfg.URL) == "" {
		return nil, errors.New("webdav: URL is required")
	}
	u, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil {
		return nil, fmt.Errorf("webdav: invalid URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("webdav: URL must be http(s) with a host")
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	rootStr := strings.TrimRight(u.String(), "/") + "/"
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CACert != "" {
		pem, err := os.ReadFile(cfg.CACert)
		if err != nil {
			return nil, fmt.Errorf("webdav: read ca_cert: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("webdav: ca_cert %s contains no valid PEM certificates", cfg.CACert)
		}
		tlsCfg.RootCAs = pool
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 90 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
	}
	b := &Backend{
		base: u, rootStr: rootStr, username: cfg.Username, password: cfg.Password,
		authSet:      cfg.Username != "" || cfg.Password != "",
		client:       &http.Client{Transport: transport},
		propfindBody: `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/><D:getetag/><D:getcontentlength/><D:getlastmodified/></D:prop></D:propfind>`,
	}
	// Root collection is assumed to exist; mark it known.
	b.dirs.Store("", true)
	return b, nil
}

func (b *Backend) Kind() string { return "webdav" }

func escapeKey(key string) string {
	key = strings.TrimPrefix(key, "/")
	if key == "" {
		return ""
	}
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func (b *Backend) objectURL(key string) string {
	if key == "" {
		return b.rootStr
	}
	return b.rootStr + escapeKey(key)
}

func (b *Backend) collectionURL(dirKey string) string {
	if dirKey == "" {
		return b.rootStr
	}
	return b.rootStr + escapeKey(dirKey) + "/"
}

func (b *Backend) newRequest(ctx context.Context, method, rawURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if b.authSet {
		req.SetBasicAuth(b.username, b.password)
	}
	return req, nil
}

// do executes a WebDAV request with bounded retries for 429/503 responses that
// carry usable Retry-After guidance (or a short exponential fallback). Retries
// require a replayable request body; non-replayable uploads return the response
// to the caller so mapStatus can report it as a transient error.
func (b *Backend) do(req *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		tryReq := req
		if attempt > 0 {
			tryReq = req.Clone(req.Context())
			if req.Body != nil {
				body, gerr := req.GetBody()
				if gerr != nil {
					return nil, fmt.Errorf("%w: replay webdav request body: %v", storage.ErrTransient, gerr)
				}
				tryReq.Body = body
			}
		}
		resp, err := b.client.Do(tryReq)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: webdav transport: %v", storage.ErrTransient, err)
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt < 2 {
			wait, ok := retryAfterDelay(resp.Header.Get("Retry-After"), attempt)
			if !ok || (req.Body != nil && req.GetBody == nil) {
				return resp, nil
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			timer := time.NewTimer(wait)
			select {
			case <-req.Context().Done():
				timer.Stop()
				return nil, req.Context().Err()
			case <-timer.C:
			}
			continue
		}
		return resp, nil
	}
}

// retryAfterDelay interprets Retry-After (delta seconds or HTTP date), falling
// back to a short exponential delay. Delays above 5 seconds are not retried.
func retryAfterDelay(header string, attempt int) (time.Duration, bool) {
	const maxWait = 5 * time.Second
	h := strings.TrimSpace(header)
	var d time.Duration
	if h != "" {
		if secs, err := strconv.Atoi(h); err == nil {
			if secs < 0 {
				return 0, false
			}
			d = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(h); err == nil {
			d = time.Until(t)
			if d < 0 {
				d = 0
			}
		}
	}
	if d == 0 {
		d = time.Duration(attempt+1) * 200 * time.Millisecond
	}
	if d > maxWait {
		return 0, false
	}
	return d, true
}

func mapStatus(resp *http.Response, op, key string) error {
	code := resp.StatusCode
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	resp.Body.Close()
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 160 {
		snippet = snippet[:160]
	}
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return fmt.Errorf("%w: %s %s: HTTP %d %s", storage.ErrUnauthorized, op, key, code, snippet)
	case code == http.StatusPreconditionFailed:
		return fmt.Errorf("%w: %s %s: HTTP 412 %s", storage.ErrPreconditionFailed, op, key, snippet)
	case code == http.StatusLocked:
		return fmt.Errorf("%w: %s %s: HTTP 423 %s", storage.ErrLocked, op, key, snippet)
	case code == http.StatusNotFound:
		return fmt.Errorf("%w: %s %s", storage.ErrNotFound, op, key)
	case code == http.StatusTooManyRequests || code >= 500:
		return fmt.Errorf("%w: %s %s: HTTP %d %s", storage.ErrTransient, op, key, code, snippet)
	case code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented:
		return fmt.Errorf("%w: %s %s: HTTP %d %s", storage.ErrUnsupported, op, key, code, snippet)
	default:
		return fmt.Errorf("%w: %s %s: HTTP %d %s", storage.ErrPermanent, op, key, code, snippet)
	}
}

func parseObjectInfo(key string, h http.Header) storage.ObjectInfo {
	info := storage.ObjectInfo{Key: key, ETag: storage.NormalizeETag(h.Get("ETag"))}
	if n, err := strconv.ParseInt(strings.TrimSpace(h.Get("Content-Length")), 10, 64); err == nil {
		info.Size = n
	}
	if t, err := http.ParseTime(h.Get("Last-Modified")); err == nil {
		info.ModTime = t
	}
	return info
}

func (b *Backend) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	req, err := b.newRequest(ctx, http.MethodHead, b.objectURL(key), nil)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	resp, err := b.do(req)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return storage.ObjectInfo{}, mapStatus(resp, "HEAD", key)
	}
	info := parseObjectInfo(key, resp.Header)
	resp.Body.Close()
	return info, nil
}

func (b *Backend) Get(ctx context.Context, key string) (io.ReadCloser, storage.ObjectInfo, error) {
	req, err := b.newRequest(ctx, http.MethodGet, b.objectURL(key), nil)
	if err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	resp, err := b.do(req)
	if err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, storage.ObjectInfo{}, mapStatus(resp, "GET", key)
	}
	return resp.Body, parseObjectInfo(key, resp.Header), nil
}

func (b *Backend) ensureDir(ctx context.Context, dirKey string) error {
	if dirKey == "" {
		return nil
	}
	if _, ok := b.dirs.Load(dirKey); ok {
		return nil
	}
	// Ensure ancestors first (cheap if cached).
	parts := strings.Split(dirKey, "/")
	cur := ""
	for i, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		if _, ok := b.dirs.Load(cur); ok {
			continue
		}
		req, err := b.newRequest(ctx, "MKCOL", b.collectionURL(cur), nil)
		if err != nil {
			return err
		}
		resp, err := b.do(req)
		if err != nil {
			return err
		}
		switch resp.StatusCode {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent:
			resp.Body.Close()
			b.dirs.Store(cur, true)
		case http.StatusMethodNotAllowed, http.StatusConflict:
			// 405: already exists; 409 can occur under concurrent creation of parent.
			resp.Body.Close()
			if i == len(parts)-1 {
				b.dirs.Store(cur, true)
			}
		default:
			return mapStatus(resp, "MKCOL", cur)
		}
	}
	return nil
}

func (b *Backend) ensureParents(ctx context.Context, key string) error {
	key = strings.TrimPrefix(key, "/")
	idx := strings.LastIndex(key, "/")
	if idx < 0 {
		return nil
	}
	return b.ensureDir(ctx, key[:idx])
}

func (b *Backend) Put(ctx context.Context, key string, r io.Reader, size int64, pre *storage.Precondition) (storage.ObjectInfo, error) {
	if err := b.ensureParents(ctx, key); err != nil {
		return storage.ObjectInfo{}, err
	}
	req, err := b.newRequest(ctx, http.MethodPut, b.objectURL(key), r)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	req.ContentLength = size
	if size < 0 {
		req.ContentLength = -1
	}
	if pre != nil {
		if pre.IfMatch != "" {
			req.Header.Set("If-Match", quoteETag(pre.IfMatch))
		}
		if pre.IfNoneMatch != "" {
			if pre.IfNoneMatch == "*" {
				req.Header.Set("If-None-Match", "*")
			} else {
				req.Header.Set("If-None-Match", quoteETag(pre.IfNoneMatch))
			}
		}
		if pre.LockToken != "" {
			req.Header.Set("If", "(<"+pre.LockToken+">)")
		}
	}
	resp, err := b.do(req)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		info := parseObjectInfo(key, resp.Header)
		resp.Body.Close()
		if info.Size == 0 && size >= 0 {
			info.Size = size
		}
		return info, nil
	case http.StatusConflict:
		return storage.ObjectInfo{}, mapStatus(resp, "PUT", key)
	default:
		return storage.ObjectInfo{}, mapStatus(resp, "PUT", key)
	}
}

func quoteETag(e string) string {
	e = storage.NormalizeETag(e)
	return `"` + e + `"`
}

func (b *Backend) Delete(ctx context.Context, key string) error {
	return b.DeletePrecondition(ctx, key, nil)
}

// DeletePrecondition deletes an object and, when pre.LockToken is set, sends
// the WebDAV If header required to delete a locked resource.
func (b *Backend) DeletePrecondition(ctx context.Context, key string, pre *storage.Precondition) error {
	req, err := b.newRequest(ctx, http.MethodDelete, b.objectURL(key), nil)
	if err != nil {
		return err
	}
	if pre != nil && pre.LockToken != "" {
		req.Header.Set("If", "(<"+pre.LockToken+">)")
	}
	resp, err := b.do(req)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound, http.StatusAccepted, http.StatusMultiStatus:
		resp.Body.Close()
		return nil
	default:
		return mapStatus(resp, "DELETE", key)
	}
}

// DeleteCollection removes a collection previously created with MKCOL. It is
// a no-op when the collection no longer exists.
func (b *Backend) DeleteCollection(ctx context.Context, prefix string) error {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" || prefix == "." {
		return fmt.Errorf("webdav: refusing to delete the storage root collection")
	}
	req, err := b.newRequest(ctx, http.MethodDelete, b.collectionURL(prefix), nil)
	if err != nil {
		return err
	}
	resp, err := b.do(req)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound, http.StatusAccepted, http.StatusMultiStatus:
		resp.Body.Close()
		b.forgetDirs(prefix)
		return nil
	default:
		return mapStatus(resp, "DELETE", prefix)
	}
}

// forgetDirs drops cached collection markers for prefix and its descendants so
// that a later MkdirExclusive on the same path issues a fresh MKCOL.
func (b *Backend) forgetDirs(prefix string) {
	b.dirs.Range(func(k, _ any) bool {
		key, ok := k.(string)
		if ok && (key == prefix || strings.HasPrefix(key, prefix+"/")) {
			b.dirs.Delete(key)
		}
		return true
	})
}

func (b *Backend) MkdirExclusive(ctx context.Context, prefix string) error {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return storage.ErrAlreadyExists
	}
	parent := ""
	if idx := strings.LastIndex(prefix, "/"); idx >= 0 {
		parent = prefix[:idx]
	}
	if err := b.ensureDir(ctx, parent); err != nil {
		return err
	}
	req, err := b.newRequest(ctx, "MKCOL", b.collectionURL(prefix), nil)
	if err != nil {
		return err
	}
	resp, err := b.do(req)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK, http.StatusNoContent:
		resp.Body.Close()
		b.dirs.Store(prefix, true)
		return nil
	case http.StatusMethodNotAllowed:
		resp.Body.Close()
		return storage.ErrAlreadyExists
	default:
		return mapStatus(resp, "MKCOL", prefix)
	}
}

type propfindMultistatus struct {
	Responses []propfindResponse `xml:"response"`
}

type propfindResponse struct {
	Href     string             `xml:"href"`
	Propstat []propfindPropstat `xml:"propstat"`
}

type propfindPropstat struct {
	Prop propfindProp `xml:"prop"`
}

type propfindProp struct {
	ETag          string          `xml:"getetag"`
	ContentLength string          `xml:"getcontentlength"`
	LastModified  string          `xml:"getlastmodified"`
	ResourceType  propfindResType `xml:"resourcetype"`
}

type propfindResType struct {
	Collection *struct{} `xml:"collection"`
}

type davEntry struct {
	Key   string
	IsDir bool
	Info  storage.ObjectInfo
}

func (b *Backend) keyFromHref(reqURL *url.URL, href string) (string, bool, error) {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", false, err
	}
	resolved := reqURL.ResolveReference(ref)
	basePath := strings.TrimRight(b.base.Path, "/")
	p := resolved.Path
	isDir := strings.HasSuffix(href, "/") || strings.HasSuffix(p, "/")
	p = strings.TrimRight(p, "/")
	if p == basePath {
		return "", isDir, nil
	}
	if !strings.HasPrefix(p, basePath+"/") {
		return "", false, fmt.Errorf("href %q is outside storage root %q", href, basePath)
	}
	rel := strings.TrimPrefix(p, basePath+"/")
	return rel, isDir, nil
}

func (b *Backend) propfind(ctx context.Context, dirKey string) ([]davEntry, error) {
	raw := b.collectionURL(dirKey)
	req, err := b.newRequest(ctx, "PROPFIND", raw, strings.NewReader(b.propfindBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", `application/xml; charset="utf-8"`)
	resp, err := b.do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusMultiStatus {
		if resp.StatusCode == http.StatusNotFound && dirKey != "" {
			resp.Body.Close()
			return nil, nil
		}
		return nil, mapStatus(resp, "PROPFIND", dirKey)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%w: read PROPFIND: %v", storage.ErrTransient, err)
	}
	var ms propfindMultistatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return nil, fmt.Errorf("%w: parse PROPFIND XML: %v", storage.ErrPermanent, err)
	}
	reqURL := req.URL
	entries := make([]davEntry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		key, hrefDir, err := b.keyFromHref(reqURL, r.Href)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", storage.ErrPermanent, err)
		}
		if key == dirKey {
			continue // self
		}
		if len(r.Propstat) == 0 {
			continue
		}
		prop := r.Propstat[0].Prop
		isDir := prop.ResourceType.Collection != nil || hrefDir
		if isDir {
			entries = append(entries, davEntry{Key: key, IsDir: true})
			continue
		}
		info := storage.ObjectInfo{Key: key, ETag: storage.NormalizeETag(prop.ETag)}
		if n, err := strconv.ParseInt(strings.TrimSpace(prop.ContentLength), 10, 64); err == nil {
			info.Size = n
		}
		if t, err := http.ParseTime(strings.TrimSpace(prop.LastModified)); err == nil {
			info.ModTime = t
		}
		entries = append(entries, davEntry{Key: key, Info: info})
	}
	return entries, nil
}

// List recursively walks collections relevant to prefix and returns all matching
// objects in a single page (NextCursor is always empty).
func (b *Backend) List(ctx context.Context, prefix, cursor string) (storage.ListPage, error) {
	prefix = strings.TrimPrefix(prefix, "/")
	var out []storage.ObjectInfo
	visited := map[string]bool{}
	var walk func(dirKey string) error
	walk = func(dirKey string) error {
		if visited[dirKey] {
			return nil
		}
		visited[dirKey] = true
		entries, err := b.propfind(ctx, dirKey)
		if err != nil {
			if dirKey == "" {
				return err
			}
			return err
		}
		for _, e := range entries {
			if e.Key == "" {
				continue
			}
			if e.IsDir {
				withSlash := e.Key + "/"
				// Descend only if the directory intersects the requested prefix.
				if prefix == "" || strings.HasPrefix(withSlash, prefix) || strings.HasPrefix(prefix, withSlash) {
					if err := walk(e.Key); err != nil {
						return err
					}
				}
				continue
			}
			if strings.HasPrefix(e.Key, prefix) {
				out = append(out, e.Info)
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return storage.ListPage{}, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return storage.ListPage{Objects: out}, nil
}

var lockInfoBody = `<?xml version="1.0" encoding="utf-8"?><D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner><D:href>gitol</D:href></D:owner></D:lockinfo>`

func timeoutHeader(timeout time.Duration) string {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	secs := int(timeout / time.Second)
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("Second-%d", secs)
}

func stripToken(h string) string {
	return strings.Trim(strings.TrimSpace(h), "<> ")
}

func (b *Backend) Lock(ctx context.Context, key string, timeout time.Duration) (string, error) {
	req, err := b.newRequest(ctx, "LOCK", b.objectURL(key), strings.NewReader(lockInfoBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", `application/xml; charset="utf-8"`)
	req.Header.Set("Timeout", timeoutHeader(timeout))
	req.Header.Set("Depth", "0")
	resp, err := b.do(req)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", mapStatus(resp, "LOCK", key)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	resp.Body.Close()
	token := stripToken(resp.Header.Get("Lock-Token"))
	if token == "" {
		var parsed struct {
			Active []struct {
				Token string `xml:"locktoken>href"`
			} `xml:"lockdiscovery>activelock"`
		}
		if xml.Unmarshal(body, &parsed) == nil && len(parsed.Active) > 0 {
			token = stripToken(parsed.Active[0].Token)
		}
	}
	if token == "" {
		return "", fmt.Errorf("%w: LOCK %s returned no lock token", storage.ErrPermanent, key)
	}
	return token, nil
}

func (b *Backend) RefreshLock(ctx context.Context, key, token string, timeout time.Duration) error {
	req, err := b.newRequest(ctx, "LOCK", b.objectURL(key), nil)
	if err != nil {
		return err
	}
	req.Header.Set("If", "(<"+token+">)")
	req.Header.Set("Timeout", timeoutHeader(timeout))
	resp, err := b.do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusMultiStatus || resp.StatusCode == http.StatusNoContent {
		resp.Body.Close()
		return nil
	}
	if resp.StatusCode == http.StatusPreconditionFailed || resp.StatusCode == http.StatusLocked {
		resp.Body.Close()
		return fmt.Errorf("%w: refresh lock %s", storage.ErrLocked, key)
	}
	return mapStatus(resp, "LOCK refresh", key)
}

func (b *Backend) Unlock(ctx context.Context, key, token string) error {
	req, err := b.newRequest(ctx, "UNLOCK", b.objectURL(key), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Lock-Token", "<"+token+">")
	resp, err := b.do(req)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK, http.StatusNotFound:
		resp.Body.Close()
		return nil
	case http.StatusConflict, http.StatusPreconditionFailed:
		resp.Body.Close()
		return fmt.Errorf("%w: unlock %s", storage.ErrLocked, key)
	default:
		return mapStatus(resp, "UNLOCK", key)
	}
}

var _ storage.Backend = (*Backend)(nil)
var _ storage.Locker = (*Backend)(nil)

// ListDir lists immediate children of a collection using one Depth: 1 PROPFIND.
func (b *Backend) ListDir(ctx context.Context, prefix string) ([]storage.DirEntry, error) {
	prefix = strings.Trim(prefix, "/")
	entries, err := b.propfind(ctx, prefix)
	if err != nil {
		return nil, err
	}
	dirPrefix := ""
	if prefix != "" {
		dirPrefix = prefix + "/"
	}
	var out []storage.DirEntry
	for _, e := range entries {
		if !strings.HasPrefix(e.Key, dirPrefix) {
			continue
		}
		name := strings.TrimPrefix(e.Key, dirPrefix)
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		out = append(out, storage.DirEntry{Name: name, IsDir: e.IsDir})
	}
	return out, nil
}
