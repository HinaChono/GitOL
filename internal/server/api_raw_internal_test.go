package server

import "testing"

func TestSafeRawContentType(t *testing.T) {
	cases := []struct {
		name       string
		wantType   string
		wantInline bool
	}{
		{"logo.svg", "image/svg+xml", true},
		{"photo.PNG", "image/png", true},
		{"pic.webp", "image/webp", true},
		{"diagram.jpg", "image/jpeg", true},
		{"index.html", "application/octet-stream", false},
		{"app.js", "application/octet-stream", false},
		{"style.css", "application/octet-stream", false},
		{"data.json", "text/plain; charset=utf-8", true},
		{"notes.md", "text/plain; charset=utf-8", true},
		{"unknown.zzz", "application/octet-stream", false},
	}
	for _, tc := range cases {
		ct, inline := safeRawContentType(tc.name)
		if ct != tc.wantType || inline != tc.wantInline {
			t.Errorf("safeRawContentType(%q) = (%q, %v), want (%q, %v)", tc.name, ct, inline, tc.wantType, tc.wantInline)
		}
	}
}
