package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadDefaultsAndEnvInterpolation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TEST_S3_KEY", "secret-access")
	t.Setenv("TEST_S3_SECRET", "secret-key")
	path := writeFile(t, dir, "gitol.toml", `
[server]
public_url = "http://127.0.0.1:7280"

[[storages]]
id = "s3-home"
type = "s3"
endpoint = "https://s3.example.com"
region = "us-east-1"
bucket = "my-gitol"
prefix = "/gitol/"
access_key = "${TEST_S3_KEY}"
secret_key = "${TEST_S3_SECRET}"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Bind != "127.0.0.1:7280" {
		t.Errorf("default bind = %q", cfg.Server.Bind)
	}
	if cfg.Server.DefaultOwner != "gitol" {
		t.Errorf("default owner = %q", cfg.Server.DefaultOwner)
	}
	if !cfg.Server.RequirePQ() {
		t.Errorf("tls_require_pq should default true")
	}
	if cfg.Git.MinVersion != "2.40" {
		t.Errorf("default min git version = %q", cfg.Git.MinVersion)
	}
	if cfg.Cache.MaxBytes != 1<<30 {
		t.Errorf("default cache max = %d", cfg.Cache.MaxBytes)
	}
	resolved, err := cfg.ResolveStorages()
	if err != nil {
		t.Fatalf("ResolveStorages: %v", err)
	}
	if len(resolved) != 1 {
		t.Fatalf("resolved len = %d", len(resolved))
	}
	rs := resolved[0]
	if rs.AccessKey != "secret-access" || rs.SecretKey != "secret-key" {
		t.Errorf("secrets not interpolated: %+v", rs)
	}
	if rs.Prefix != "gitol" {
		t.Errorf("prefix = %q, want normalized gitol", rs.Prefix)
	}
	if !rs.PathStyle {
		t.Errorf("path_style should default true")
	}
	if rs.Coordination != "auto" {
		t.Errorf("coordination = %q", rs.Coordination)
	}
}

func TestMissingEnvVarFails(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "gitol.toml", `
[server]
public_url = "http://127.0.0.1:7280"
[[storages]]
id = "dav"
type = "webdav"
url = "https://dav.example.com/gitol"
password = "${GITOL_TEST_MISSING_VAR}"
`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "GITOL_TEST_MISSING_VAR") {
		t.Fatalf("Load error = %v, want missing env var error", err)
	}
}

func TestPublicURLRejectsPathPrefix(t *testing.T) {
	for _, raw := range []string{"https://example.com/gitol", "https://example.com?x=1", "ftp://example.com", "https://example.com/#f"} {
		dir := t.TempDir()
		path := writeFile(t, dir, "gitol.toml", "[server]\npublic_url = \""+raw+"\"\n")
		if _, err := Load(path); err == nil {
			t.Errorf("Load accepted public_url %q", raw)
		}
	}
	for _, raw := range []string{"https://example.com", "https://example.com/", "http://127.0.0.1:7280"} {
		dir := t.TempDir()
		path := writeFile(t, dir, "gitol.toml", "[server]\npublic_url = \""+raw+"\"\n")
		if _, err := Load(path); err != nil {
			t.Errorf("Load rejected valid public_url %q: %v", raw, err)
		}
	}
}

func TestStorageValidation(t *testing.T) {
	cfg := Default()
	cfg.Storages = []StorageConfig{{ID: "Bad_ID", Type: "s3"}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid storage id/type fields to fail")
	}
	cfg.Storages = []StorageConfig{{ID: "ok", Type: "ftp"}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected unsupported type to fail")
	}
	cfg.Storages = []StorageConfig{
		{ID: "a", Type: "webdav", URL: "https://dav.example.com/x"},
		{ID: "a", Type: "webdav", URL: "https://dav.example.com/y"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected duplicate ids to fail")
	}
}

func TestFingerprintChangesWithSecret(t *testing.T) {
	base := ResolvedStorage{ID: "s3", Type: "s3", Endpoint: "https://s3", Region: "r", Bucket: "b", AccessKey: "a", SecretKey: "s1", PathStyle: true}
	other := base
	other.SecretKey = "s2"
	f1, err := base.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	f2, _ := other.Fingerprint()
	if f1 == f2 {
		t.Fatal("fingerprint should change when secret changes")
	}
	f3, _ := base.Fingerprint()
	if f1 != f3 {
		t.Fatal("fingerprint should be deterministic")
	}
}

func TestStoreUpdatePreservesRawPlaceholders(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STORE_KEY", "resolved-access")
	path := writeFile(t, dir, "gitol.toml", `
[server]
public_url = "http://127.0.0.1:7280"
[[storages]]
id = "s3-home"
type = "s3"
endpoint = "https://s3.example.com"
region = "us-east-1"
bucket = "my-gitol"
access_key = "${STORE_KEY}"
secret_key = "literal-secret"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{Path: path}
	err = store.UpdateStorages(func(list []StorageConfig) ([]StorageConfig, error) {
		if len(list) != 1 || list[0].AccessKey != "${STORE_KEY}" {
			t.Errorf("raw placeholder not preserved: %+v", list)
		}
		list[0].Description = "kept"
		list = append(list, StorageConfig{ID: "dav", Type: "webdav", URL: "https://dav.example.com/gitol"})
		return list, nil
	})
	if err != nil {
		t.Fatalf("UpdateStorages: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "${STORE_KEY}") {
		t.Fatalf("saved config lost env placeholder:\n%s", raw)
	}
	if strings.Contains(string(raw), "resolved-access") {
		t.Fatalf("saved config leaked resolved secret:\n%s", raw)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(loaded.Storages) != 2 || loaded.Storages[0].Description != "kept" {
		t.Fatalf("stored config mismatch: %+v", loaded.Storages)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm()&0o077 != 0 {
		t.Errorf("config file mode = %v, want no group/other perms", info.Mode().Perm())
	}
	_ = cfg
}

func TestDataDirPathRelativeToConfig(t *testing.T) {
	cfg := Default()
	cfg.Server.DataDir = "./data"
	got := cfg.DataDirPath("/etc/gitol/config.toml")
	if got != "/etc/gitol/data" {
		t.Errorf("DataDirPath = %q", got)
	}
	cfg.Server.DataDir = "/var/lib/gitol"
	if cfg.DataDirPath("/etc/gitol/config.toml") != "/var/lib/gitol" {
		t.Errorf("absolute data dir changed")
	}
}

func TestEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "gitol.toml", "[server]\npublic_url = \"http://127.0.0.1:7280\"\n")
	t.Setenv("GITOL_SERVER_BIND", "0.0.0.0:8080")
	t.Setenv("GITOL_DATA_DIR", "/tmp/gitol-data")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Bind != "0.0.0.0:8080" || cfg.Server.DataDir != "/tmp/gitol-data" {
		t.Errorf("env overrides not applied: bind=%q data=%q", cfg.Server.Bind, cfg.Server.DataDir)
	}
}
