package mem_test

import (
	"context"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/mem"
	"github.com/HinaChono/GitOL/internal/core/storage/storagetest"
)

func TestConformanceModes(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		opts mem.Options
	}{
		{"cas", mem.DefaultOptions()},
		{"server-lock", mem.Options{ConditionalPut: false, ExclusiveDir: true, ServerLock: true, ReadAfterWrite: true}},
		{"limited", mem.Options{ConditionalPut: false, ReadAfterWrite: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := mem.New(tc.opts)
			res, err := storage.Probe(ctx, b, storage.ProbeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			storagetest.RunConformance(t, b, res.Capabilities)
		})
	}
}
