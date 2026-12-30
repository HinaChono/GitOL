package s3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/s3"
	"github.com/HinaChono/GitOL/internal/core/storage/storagetest"
)

// newTestBackend connects to an S3-compatible test endpoint (VersityGW/MinIO)
// when GITOL_TEST_S3_ENDPOINT is set; otherwise the test is skipped.
func newTestBackend(t *testing.T) *s3.Backend {
	t.Helper()
	endpoint := os.Getenv("GITOL_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("GITOL_TEST_S3_ENDPOINT not set; skipping live S3 integration test")
	}
	region := os.Getenv("GITOL_TEST_S3_REGION")
	if region == "" {
		region = "us-east-1"
	}
	b, err := s3.New(context.Background(), s3.Config{
		Endpoint: endpoint, Region: region,
		Bucket: os.Getenv("GITOL_TEST_S3_BUCKET"), Prefix: os.Getenv("GITOL_TEST_S3_PREFIX"),
		AccessKey: os.Getenv("GITOL_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("GITOL_TEST_S3_SECRET_KEY"),
		PathStyle: true,
	})
	if err != nil {
		t.Fatalf("s3.New: %v", err)
	}
	return b
}

func TestS3ConfigValidation(t *testing.T) {
	if _, err := s3.New(context.Background(), s3.Config{}); err == nil {
		t.Fatal("empty config must fail")
	}
}

func TestS3LiveConformanceAndProbe(t *testing.T) {
	b := newTestBackend(t)
	ctx := context.Background()
	res, err := storage.Probe(ctx, b, storage.ProbeOptions{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	t.Logf("probe result: tier=%s mode=%s caps=%+v warnings=%v", res.Tier, res.PreferredMode, res.Capabilities, res.Warnings)
	if !res.Capabilities.ConditionalPut {
		t.Errorf("S3 endpoint did not pass conditional write probe: %+v", res.Capabilities)
	}
	if res.Tier != storage.TierFull || res.PreferredMode != storage.ModeCAS {
		t.Errorf("unexpected tier/mode: %v/%v", res.Tier, res.PreferredMode)
	}
	storagetest.RunConformance(t, b, res.Capabilities)

	// Prefix isolation and recursive listing.
	prefix := "s3test-" + strings.ReplaceAll(t.Name(), "/", "-") + "/"
	if _, err := b.Put(ctx, prefix+"a/b/c.txt", strings.NewReader("hello"), 5, nil); err != nil {
		t.Fatal(err)
	}
	rc, info, err := b.Get(ctx, prefix+"a/b/c.txt")
	if err != nil || info.Size != 5 {
		t.Fatalf("Get nested: %v %+v", err, info)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "hello" {
		t.Fatalf("data = %q", data)
	}
	objs, err := storage.ListAll(ctx, b, prefix)
	if err != nil || len(objs) != 1 || objs[0].Key != prefix+"a/b/c.txt" {
		t.Fatalf("ListAll = %+v, %v", objs, err)
	}
	if err := b.Delete(ctx, prefix+"a/b/c.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Stat(ctx, prefix+"a/b/c.txt"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat after delete = %v", err)
	}
	if err := b.MkdirExclusive(ctx, "x"); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("MkdirExclusive = %v, want ErrUnsupported", err)
	}
	// Multipart upload (> threshold) with unknown/known size.
	big := bytes.Repeat([]byte("m"), 17*1024*1024)
	key := prefix + "big.bin"
	info, err = b.Put(ctx, key, bytes.NewReader(big), int64(len(big)), nil)
	if err != nil {
		t.Fatalf("multipart Put: %v", err)
	}
	if info.Size != int64(len(big)) {
		t.Fatalf("multipart size = %d", info.Size)
	}
	rc, _, err = b.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, big) {
		t.Fatal("multipart content mismatch")
	}
	_ = b.Delete(ctx, key)
}
