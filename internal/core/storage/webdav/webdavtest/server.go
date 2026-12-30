// Package webdavtest provides a programmable in-memory WebDAV server used as a
// conformance fixture for the GitOL WebDAV adapter. It implements GET, HEAD,
// PUT, DELETE, MKCOL, PROPFIND (Depth 1), and optionally conditional requests
// and exclusive LOCK/UNLOCK with token enforcement.
package webdavtest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Options struct {
	BasePath       string
	ConditionalPut bool
	ServerLock     bool
	AuthUser       string
	AuthPass       string
	Now            func() time.Time
}

type obj struct {
	data    []byte
	etag    string
	modTime time.Time
}

type lockRec struct {
	token   string
	path    string
	expires time.Time
}

type Server struct {
	opts   Options
	base   string
	mu     sync.Mutex
	objs   map[string]*obj
	dirs   map[string]bool
	locks  map[string]*lockRec
	seq    uint64
	lockID uint64
	http   *httptest.Server
	URL    string
}

// NewServer starts an httptest WebDAV server. URL is the storage root URL
// (base path included, with trailing slash) to pass into webdav.New.
func NewServer(opts Options) *Server {
	if opts.BasePath == "" {
		opts.BasePath = "/dav"
	}
	if !strings.HasPrefix(opts.BasePath, "/") {
		opts.BasePath = "/" + opts.BasePath
	}
	opts.BasePath = strings.TrimRight(opts.BasePath, "/")
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Server{opts: opts, base: opts.BasePath, objs: map[string]*obj{}, dirs: map[string]bool{}, locks: map[string]*lockRec{}}
	s.dirs[opts.BasePath] = true
	ts := httptest.NewServer(http.HandlerFunc(s.handle))
	s.http = ts
	s.URL = ts.URL + opts.BasePath + "/"
	return s
}

func (s *Server) Close() { s.http.Close() }

func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.handle) }

func (s *Server) now() time.Time { return s.opts.Now() }

// ObjectKeys returns all object paths relative to BasePath (for assertions).
func (s *Server) ObjectKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.objs))
	for p := range s.objs {
		out = append(out, strings.TrimPrefix(p, s.base+"/"))
	}
	sort.Strings(out)
	return out
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if s.opts.AuthUser != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != s.opts.AuthUser || p != s.opts.AuthPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="webdavtest"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	// Decode and clean URL path. Use EscapedPath to handle encoded segments.
	upath := r.URL.Path
	if !strings.HasPrefix(upath, s.base+"/") && upath != s.base {
		http.NotFound(w, r)
		return
	}
	clean := path.Clean(upath)
	if strings.Contains(upath, "..") || !strings.HasPrefix(clean, s.base) {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	rel := strings.TrimPrefix(clean, s.base)
	rel = strings.TrimPrefix(rel, "/")
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, PROPFIND, LOCK, UNLOCK")
		w.Header().Set("DAV", "1, 2")
		w.WriteHeader(http.StatusOK)
	case http.MethodGet, http.MethodHead:
		s.handleGet(w, r, clean, r.Method == http.MethodHead)
	case http.MethodPut:
		s.handlePut(w, r, clean)
	case http.MethodDelete:
		s.handleDelete(w, r, clean)
	case http.MethodPost:
		// MKCOL uses a custom method constant below.
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case "MKCOL":
		s.handleMkcol(w, r, clean)
	case "PROPFIND":
		s.handlePropfind(w, r, clean, rel)
	case "LOCK":
		s.handleLock(w, r, clean)
	case "UNLOCK":
		s.handleUnlock(w, r, clean)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) authzPlain(w http.ResponseWriter, r *http.Request) bool {
	return true
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, full string, head bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objs[full]
	if !ok {
		if s.dirs[full] {
			http.Error(w, "is a collection", http.StatusMethodNotAllowed)
			return
		}
		http.NotFound(w, r)
		return
	}
	w.Header().Set("ETag", `"`+o.etag+`"`)
	w.Header().Set("Last-Modified", o.modTime.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(o.data)))
	w.WriteHeader(http.StatusOK)
	if !head {
		_, _ = w.Write(o.data)
	}
}

func parseIfTokens(h string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.FieldsFunc(h, func(r rune) bool { return r == '<' || r == '>' || r == '(' || r == ')' || r == ' ' || r == '\t' }) {
		if part != "" {
			out[strings.TrimSpace(part)] = true
		}
	}
	return out
}

// lockedLocked returns active lock for full path (exact only) and cleans expired locks.
func (s *Server) activeLockLocked(full string) *lockRec {
	now := s.now()
	for k, l := range s.locks {
		if now.After(l.expires) {
			delete(s.locks, k)
		}
	}
	return s.locks[full]
}

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request, full string) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirs[full] {
		http.Error(w, "cannot overwrite collection", http.StatusMethodNotAllowed)
		return
	}
	parent := path.Dir(full)
	if !s.dirs[parent] {
		http.Error(w, "parent collection does not exist", http.StatusConflict)
		return
	}
	existing, exists := s.objs[full]
	if s.opts.ServerLock {
		if l := s.activeLockLocked(full); l != nil {
			tokens := parseIfTokens(r.Header.Get("If"))
			if !tokens[l.token] {
				http.Error(w, "locked", http.StatusLocked)
				return
			}
		}
	}
	if s.opts.ConditionalPut {
		if im := r.Header.Get("If-None-Match"); im != "" {
			if im == "*" && exists {
				http.Error(w, "precondition failed", http.StatusPreconditionFailed)
				return
			}
			if im != "*" && exists && normalizeETag(im) == existing.etag {
				http.Error(w, "precondition failed", http.StatusPreconditionFailed)
				return
			}
		}
		if im := r.Header.Get("If-Match"); im != "" {
			if !exists || normalizeETag(im) != existing.etag {
				http.Error(w, "precondition failed", http.StatusPreconditionFailed)
				return
			}
		}
	}
	s.seq++
	etag := fmt.Sprintf("%d-%d", s.seq, len(data))
	o := &obj{data: append([]byte(nil), data...), etag: etag, modTime: s.now()}
	s.objs[full] = o
	w.Header().Set("ETag", `"`+etag+`"`)
	if exists {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}

func normalizeETag(e string) string {
	e = strings.TrimSpace(e)
	e = strings.TrimPrefix(e, "W/")
	return strings.Trim(e, `"`)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, full string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirs[full] {
		if full == s.base {
			http.Error(w, "cannot delete root", http.StatusForbidden)
			return
		}
		if s.activeLockLocked(full) != nil {
			http.Error(w, "locked", http.StatusLocked)
			return
		}
		prefix := full + "/"
		for k := range s.objs {
			if strings.HasPrefix(k, prefix) {
				delete(s.objs, k)
			}
		}
		for d := range s.dirs {
			if strings.HasPrefix(d, prefix) {
				delete(s.dirs, d)
			}
		}
		delete(s.dirs, full)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, ok := s.objs[full]; !ok {
		http.NotFound(w, r)
		return
	}
	if l := s.activeLockLocked(full); l != nil {
		tokens := parseIfTokens(r.Header.Get("If"))
		if !tokens[l.token] {
			http.Error(w, "locked", http.StatusLocked)
			return
		}
	}
	delete(s.objs, full)
	delete(s.locks, full)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMkcol(w http.ResponseWriter, r *http.Request, full string) {
	if r.ContentLength > 0 {
		// MKCOL with a body is unsupported (RFC 4918 allows 415).
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.objs[full]; ok || s.dirs[full] {
		http.Error(w, "resource already exists", http.StatusMethodNotAllowed)
		return
	}
	parent := path.Dir(full)
	if !s.dirs[parent] {
		http.Error(w, "parent collection does not exist", http.StatusConflict)
		return
	}
	s.dirs[full] = true
	w.WriteHeader(http.StatusCreated)
}

type davMultistatus struct {
	XMLName   xml.Name      `xml:"multistatus"`
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href     string        `xml:"href"`
	Propstat []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Prop   davProp `xml:"prop"`
	Status string  `xml:"status"`
}

type davProp struct {
	ETag           string       `xml:"getetag,omitempty"`
	ContentLength  string       `xml:"getcontentlength,omitempty"`
	LastModified   string       `xml:"getlastmodified,omitempty"`
	ResourceType   davResType   `xml:"resourcetype"`
	LockDiscovery  *davLockDisc `xml:"lockdiscovery,omitempty"`
	SupportedLocks string       `xml:"lockentry,omitempty"`
}

type davResType struct {
	Collection *struct{} `xml:"collection,omitempty"`
}

type davLockDisc struct {
	ActiveLocks []davActiveLock `xml:"activelock"`
}

type davActiveLock struct {
	LockType  davLockType  `xml:"locktype"`
	LockScope davLockScope `xml:"lockscope"`
	Depth     string       `xml:"depth"`
	Owner     string       `xml:"owner,omitempty"`
	Timeout   string       `xml:"timeout"`
	LockToken davLockToken `xml:"locktoken"`
}

type davLockType struct {
	Write *struct{} `xml:"write"`
}

type davLockScope struct {
	Exclusive *struct{} `xml:"exclusive"`
}

type davLockToken struct {
	Href string `xml:"href"`
}

func hrefFor(base, full string) string {
	// Full is a cleaned absolute URL path; escape each segment.
	segs := strings.Split(strings.TrimPrefix(full, "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	href := "/" + strings.Join(segs, "/")
	if full == base {
		href += "/"
	}
	return href
}

func (s *Server) handlePropfind(w http.ResponseWriter, r *http.Request, full, rel string) {
	depth := r.Header.Get("Depth")
	if depth == "" {
		depth = "1"
	}
	s.mu.Lock()
	_, isObj := s.objs[full]
	_, isDir := s.dirs[full]
	var paths []string
	if isObj {
		paths = append(paths, full)
	} else if isDir {
		paths = append(paths, full)
		// Direct children (objects and dirs)
		for k := range s.objs {
			if path.Dir(k) == full && k != full {
				paths = append(paths, k)
			}
		}
		for d := range s.dirs {
			if path.Dir(d) == full && d != full {
				paths = append(paths, d)
			}
		}
		if depth == "infinity" {
			prefix := full + "/"
			for k := range s.objs {
				if strings.HasPrefix(k, prefix) {
					paths = append(paths, k)
				}
			}
		}
	} else {
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	sort.Strings(paths)
	ms := davMultistatus{}
	for _, p := range paths {
		resp := davResponse{Href: hrefFor(s.base, p)}
		prop := davProp{}
		if o, ok := s.objs[p]; ok {
			prop.ETag = `"` + o.etag + `"`
			prop.ContentLength = strconv.Itoa(len(o.data))
			prop.LastModified = o.modTime.UTC().Format(http.TimeFormat)
		} else {
			prop.LastModified = s.now().UTC().Format(http.TimeFormat)
			prop.ResourceType.Collection = &struct{}{}
		}
		if l := s.activeLockLocked(p); l != nil {
			prop.LockDiscovery = &davLockDisc{ActiveLocks: []davActiveLock{{
				LockType: davLockType{Write: &struct{}{}}, LockScope: davLockScope{Exclusive: &struct{}{}},
				Depth: "0", Timeout: "Second-3600", LockToken: davLockToken{Href: l.token},
			}}}
		}
		resp.Propstat = []davPropstat{{Prop: prop, Status: "HTTP/1.1 200 OK"}}
		ms.Responses = append(ms.Responses, resp)
	}
	s.mu.Unlock()
	out, err := xml.Marshal(ms)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(out)
}

func (s *Server) newLockToken() string {
	s.lockID++
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "opaquelocktoken:" + fmt.Sprintf("%d-%s", s.lockID, hex.EncodeToString(b))
}

func parseTimeout(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" || strings.EqualFold(h, "Infinite") {
		return time.Hour
	}
	for _, part := range strings.Split(h, ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "second-") {
			n, err := strconv.Atoi(part[len("Second-"):])
			if err == nil && n > 0 {
				return time.Duration(n) * time.Second
			}
		}
		if strings.HasPrefix(strings.ToLower(part), "infinite") {
			return time.Hour
		}
	}
	return time.Hour
}

func (s *Server) handleLock(w http.ResponseWriter, r *http.Request, full string) {
	if !s.opts.ServerLock {
		http.Error(w, "locking not supported", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeLockLocked(full) == nil {
		if _, ok := s.objs[full]; !ok {
			if !s.dirs[full] {
				http.NotFound(w, r)
				return
			}
		}
	}
	timeout := parseTimeout(r.Header.Get("Timeout"))
	if len(bytes.TrimSpace(body)) == 0 {
		// Refresh: requires If header with existing token.
		cur := s.activeLockLocked(full)
		tokens := parseIfTokens(r.Header.Get("If"))
		if cur == nil || !tokens[cur.token] {
			http.Error(w, "lock refresh requires matching token", http.StatusPreconditionFailed)
			return
		}
		cur.expires = s.now().Add(timeout)
		s.writeLockResponse(w, cur, http.StatusOK)
		return
	}
	// New exclusive write lock.
	if cur := s.activeLockLocked(full); cur != nil {
		http.Error(w, "already locked", http.StatusLocked)
		return
	}
	// minimal validation of lockinfo body
	if !bytes.Contains(body, []byte("lockinfo")) {
		http.Error(w, "bad lockinfo", http.StatusBadRequest)
		return
	}
	tok := s.newLockToken()
	l := &lockRec{token: tok, path: full, expires: s.now().Add(timeout)}
	s.locks[full] = l
	s.writeLockResponse(w, l, http.StatusOK)
}

func (s *Server) writeLockResponse(w http.ResponseWriter, l *lockRec, status int) {
	dur := int(time.Until(l.expires).Seconds())
	// Use current server time base rather than wall clock when custom Now is used.
	if s.now().Before(l.expires) {
		dur = int(l.expires.Sub(s.now()).Seconds())
	}
	if dur < 1 {
		dur = 1
	}
	disc := davLockDisc{ActiveLocks: []davActiveLock{{
		LockType: davLockType{Write: &struct{}{}}, LockScope: davLockScope{Exclusive: &struct{}{}},
		Depth: "0", Timeout: fmt.Sprintf("Second-%d", dur), LockToken: davLockToken{Href: l.token},
	}}}
	type propRoot struct {
		XMLName xml.Name    `xml:"prop"`
		Xmlns   string      `xml:"xmlns:D,attr"`
		Disc    davLockDisc `xml:"lockdiscovery"`
	}
	// encoding/xml does not reliably handle prefixed tag names with attrs, so emit manually.
	body := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?><D:prop xmlns:D="DAV:"><D:lockdiscovery><D:activelock><D:locktype><D:write/></D:locktype><D:lockscope><D:exclusive/></D:lockscope><D:depth>0</D:depth><D:timeout>Second-%d</D:timeout><D:locktoken><D:href>%s</D:href></D:locktoken></D:activelock></D:lockdiscovery></D:prop>`, dur, l.token)
	_ = disc
	w.Header().Set("Lock-Token", "<"+l.token+">")
	w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request, full string) {
	if !s.opts.ServerLock {
		http.Error(w, "locking not supported", http.StatusMethodNotAllowed)
		return
	}
	tok := strings.Trim(r.Header.Get("Lock-Token"), "<> ")
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.activeLockLocked(full)
	if cur == nil || cur.token != tok {
		http.Error(w, "lock token does not match", http.StatusConflict)
		return
	}
	delete(s.locks, full)
	w.WriteHeader(http.StatusNoContent)
}
