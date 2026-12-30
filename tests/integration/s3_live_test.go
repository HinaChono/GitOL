//go:build integration

package integration_test

import (
	"context"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/s3"
	"github.com/HinaChono/GitOL/internal/server"
)

// TestS3LiveTwoInstancesGitHosting runs the full two-instance Git flow against a
// real S3-compatible endpoint (VersityGW in CI). It is skipped unless
// GITOL_TEST_S3_ENDPOINT and the other GITOL_TEST_S3_* variables are set.
func TestS3LiveTwoInstancesGitHosting(t *testing.T) {
	endpoint := os.Getenv("GITOL_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("GITOL_TEST_S3_ENDPOINT not set; skipping live S3 integration test")
	}
	region := os.Getenv("GITOL_TEST_S3_REGION")
	if region == "" {
		region = "us-east-1"
	}
	bucket := os.Getenv("GITOL_TEST_S3_BUCKET")
	basePrefix := strings.Trim(os.Getenv("GITOL_TEST_S3_PREFIX"), "/")
	prefix := "it-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if basePrefix != "" {
		prefix = basePrefix + "/" + prefix
	}
	access := os.Getenv("GITOL_TEST_S3_ACCESS_KEY")
	secret := os.Getenv("GITOL_TEST_S3_SECRET_KEY")
	ctx := context.Background()

	raw, err := s3.New(ctx, s3.Config{
		Endpoint: endpoint, Region: region, Bucket: bucket, Prefix: prefix,
		AccessKey: access, SecretKey: secret, PathStyle: true,
	})
	if err != nil {
		t.Fatalf("s3.New: %v", err)
	}
	t.Cleanup(func() {
		objs, err := storage.ListAll(context.Background(), raw, "")
		if err != nil {
			t.Logf("cleanup list: %v", err)
			return
		}
		for _, o := range objs {
			_ = raw.Delete(context.Background(), o.Key)
		}
	})
	if _, err := server.InitManifest(ctx, raw, storage.ModeCAS, time.Now()); err != nil {
		t.Fatalf("InitManifest on S3: %v", err)
	}

	pathStyle := true
	cfg := config.StorageConfig{
		ID: "s3", Type: "s3", Description: "VersityGW live test",
		Endpoint: endpoint, Region: region, Bucket: bucket, Prefix: prefix, PathStyle: &pathStyle,
		AccessKey: access, SecretKey: secret, Coordination: "auto",
	}
	a := startInstance(t, "S3-A", cfg)
	b := startInstance(t, "S3-B", cfg)

	for _, in := range []*testInstance{a, b} {
		mode, err := in.app.StorageManager().EnsureWritable(ctx, "s3")
		if err != nil {
			t.Fatalf("%s EnsureWritable: %v", in.name, err)
		}
		if mode != storage.ModeCAS {
			t.Fatalf("%s S3 mode = %s, want cas", in.name, mode)
		}
	}
	if _, err := a.app.RepoManager().CreateRepoForSeed(ctx, testOwner, "s3shared", "shared live S3 repo", "main", "sha1", []string{"s3"}); err != nil {
		t.Fatalf("CreateRepo s3shared: %v", err)
	}
	if _, err := b.app.RepoManager().CreateRepoForSeed(ctx, testOwner, "s3shared", "dup", "main", "sha1", []string{"s3"}); err == nil {
		t.Fatal("S3-B unexpectedly created duplicate s3shared")
	}

	if _, err := b.app.RepoManager().Resolve(ctx, testOwner, "s3shared"); err != nil {
		t.Fatalf("B resolve s3shared: %v", err)
	}
	workA := initLocalRepo(t, a.gitURL("s3shared"), "2026-12-28T12:00:00Z")
	waitSynced(t, a, testOwner, "s3shared")
	if st := readCloudState(t, a, "s3", "s3shared"); st.Generation != 1 {
		t.Fatalf("state after S3 push: gen=%d", st.Generation)
	}
	cloneB := cloneRepo(t, b.gitURL("s3shared"), "2026-12-28T12:05:00Z")
	if got := readFile(t, cloneB, "README.md"); !strings.Contains(got, "first line") {
		t.Fatalf("S3 clone README = %q", got)
	}
	shaB := commitAndPush(t, cloneB, "README.md", "# Integration\n\nfirst line\nadded via S3 from B\n", "feat: push through S3 gateway", "2026-12-28T12:10:00+00:00")
	waitSynced(t, b, testOwner, "s3shared")
	pullRepo(t, workA, "2026-12-28T12:15:00Z")
	if got := readFile(t, workA, "README.md"); !strings.Contains(got, "added via S3 from B") {
		t.Fatalf("A did not receive B's S3 commit: %q", got)
	}
	if head := gitRun(t, workA, newGitEnv(t, "Alice Tester", "alice@example.test", "2026-12-28T12:16:00Z"), "rev-parse", "HEAD"); head != shaB {
		t.Fatalf("A HEAD = %s, want %s", head, shaB)
	}
	if st := readCloudState(t, b, "s3", "s3shared"); st.Generation != 2 {
		t.Fatalf("state after S3 round trip: gen=%d, want 2", st.Generation)
	}
	// Sanity: the shared repo is discoverable through both instances' registries.
	if meta, err := b.app.RepoManager().Resolve(ctx, testOwner, "s3shared"); err != nil || meta.Name != "s3shared" {
		t.Fatalf("B registry on S3 missing s3shared: %+v err=%v", meta, err)
	}
	_ = io.Discard
}
