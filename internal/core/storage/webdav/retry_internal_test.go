package webdav

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryAfterDelay(t *testing.T) {
	d, ok := retryAfterDelay("2", 0)
	if !ok || d != 2*time.Second {
		t.Fatalf("Retry-After 2 => %v, %v", d, ok)
	}
	if _, ok := retryAfterDelay("30", 0); ok {
		t.Fatal("Retry-After above cap should not be retried")
	}
	d, ok = retryAfterDelay("", 0)
	if !ok || d != 200*time.Millisecond {
		t.Fatalf("fallback delay => %v, %v", d, ok)
	}
	future := time.Now().Add(2 * time.Second).UTC().Format(http.TimeFormat)
	if d, ok = retryAfterDelay(future, 1); !ok || d <= 0 || d > 3*time.Second {
		t.Fatalf("HTTP-date Retry-After => %v, %v", d, ok)
	}
}

func TestDoRetries503ThenSucceeds(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	b, err := New(Config{URL: srv.URL + "/dav/"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := b.newRequest(context.Background(), http.MethodGet, srv.URL+"/probe", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := b.do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("response = %d %q, want 200 ok", resp.StatusCode, body)
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests = %d, want 3 (two 503 retries)", got)
	}
}
