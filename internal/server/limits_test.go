package server

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOpenRequestBodyLimitedRejectsGzipExpansion(t *testing.T) {
	const limit = 4096
	payload := gzipBytes(t, bytes.Repeat([]byte("a"), limit*256))
	if len(payload) >= limit {
		t.Fatalf("test payload compressed to %d bytes, need < limit %d", len(payload), limit)
	}
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(payload))
	req.Header.Set("Content-Encoding", "gzip")
	req.ContentLength = int64(len(payload))
	reader, exceeded, closeFn, err := openRequestBodyLimited(req, httptest.NewRecorder(), limit)
	if err != nil {
		t.Fatalf("openRequestBodyLimited: %v", err)
	}
	defer closeFn()
	got, readErr := io.ReadAll(reader)
	if !exceeded.Load() {
		t.Fatalf("gzip bomb was not flagged (read %d bytes)", len(got))
	}
	if readErr == nil {
		t.Fatalf("expected read error when decompressed stream exceeds limit (got %d bytes)", len(got))
	}
	if len(got) > limit {
		t.Fatalf("inflated reader delivered %d bytes beyond limit %d", len(got), limit)
	}
}

func TestOpenRequestBodyLimitedExactLimitAllowed(t *testing.T) {
	data := bytes.Repeat([]byte("b"), 64)
	// Identity encoding.
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(data))
	req.ContentLength = int64(len(data))
	reader, exceeded, closeFn, err := openRequestBodyLimited(req, httptest.NewRecorder(), 64)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	closeFn()
	if err != nil || exceeded.Load() || !bytes.Equal(got, data) {
		t.Fatalf("identity exact limit: err=%v exceeded=%v len=%d", err, exceeded.Load(), len(got))
	}

	// Gzip encoding whose inflated size equals the limit (large enough limit that
	// the gzip container itself fits inside the same byte budget).
	const gzLimit = 4096
	gzData := bytes.Repeat([]byte("b"), gzLimit)
	gz := gzipBytes(t, gzData)
	if len(gz) > gzLimit {
		t.Fatalf("compressed fixture %d bytes exceeds limit %d", len(gz), gzLimit)
	}
	req = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(gz))
	req.Header.Set("Content-Encoding", "gzip")
	req.ContentLength = int64(len(gz))
	reader, exceeded, closeFn, err = openRequestBodyLimited(req, httptest.NewRecorder(), gzLimit)
	if err != nil {
		t.Fatal(err)
	}
	got, err = io.ReadAll(reader)
	closeFn()
	if err != nil || exceeded.Load() || !bytes.Equal(got, gzData) {
		t.Fatalf("gzip exact limit: err=%v exceeded=%v len=%d", err, exceeded.Load(), len(got))
	}
}

func TestOpenRequestBodyLimitedCompressedAndContentLength(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(bytes.Repeat([]byte("c"), 65)))
	req.ContentLength = 65
	if _, _, _, err := openRequestBodyLimited(req, httptest.NewRecorder(), 64); !errors.Is(err, errRequestBodyTooLarge) {
		t.Fatalf("content-length over limit err = %v", err)
	}

	// Chunked/unknown length exceeding the compressed body cap.
	req = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(bytes.Repeat([]byte("d"), 200)))
	req.ContentLength = -1
	reader, exceeded, closeFn, err := openRequestBodyLimited(req, httptest.NewRecorder(), 64)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()
	_, _ = io.Copy(io.Discard, reader)
	if !exceeded.Load() {
		t.Fatal("oversized compressed body was not flagged")
	}
}

func TestArchiveLimitWriterCapsOutput(t *testing.T) {
	var buf bytes.Buffer
	lw := &archiveLimitWriter{w: &buf, remaining: 10}
	if n, err := lw.Write([]byte("123456")); err != nil || n != 6 {
		t.Fatalf("first write = %d, %v", n, err)
	}
	n, err := lw.Write([]byte("abcdef"))
	if !errors.Is(err, errArchiveTooLarge) || n != 4 || !lw.exceeded {
		t.Fatalf("second write = %d, %v exceeded=%v", n, err, lw.exceeded)
	}
	if n, err := lw.Write([]byte("x")); !errors.Is(err, errArchiveTooLarge) || n != 0 {
		t.Fatalf("third write = %d, %v", n, err)
	}
	if buf.String() != "123456abcd" {
		t.Fatalf("buffer = %q, want prefix capped at 10 bytes", buf.String())
	}
}
