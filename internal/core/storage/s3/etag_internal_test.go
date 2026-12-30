package s3

import "testing"

func TestQuoteETagHeader(t *testing.T) {
	cases := map[string]string{
		`"abc123"`: `"abc123"`,
		`abc123`:   `"abc123"`,
		`W/"abc"`:  `"abc"`,
	}
	for in, want := range cases {
		if got := quoteETagHeader(in); got != want {
			t.Errorf("quoteETagHeader(%q) = %q, want %q", in, got, want)
		}
	}
}
