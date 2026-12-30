package config_test

import (
	"testing"

	"github.com/HinaChono/GitOL/internal/config"
)

func TestValidateRejectsDuplicateStorageRoots(t *testing.T) {
	cfg := config.Default()
	cfg.Storages = []config.StorageConfig{
		{ID: "dav1", Type: "webdav", URL: "https://DAV.example.com:443/dav/root/"},
		{ID: "dav2", Type: "webdav", URL: "https://dav.example.com/dav/root"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("two WebDAV connections pointing at the same normalized root must be rejected")
	}

	cfg = config.Default()
	cfg.Storages = []config.StorageConfig{
		{ID: "s31", Type: "s3", Endpoint: "https://s3.example.com/", Region: "us-east-1", Bucket: "bucket", Prefix: "/gitol/", AccessKey: "test-access", SecretKey: "test-secret"},
		{ID: "s32", Type: "s3", Endpoint: "https://s3.example.com", Region: "us-east-1", Bucket: "bucket", Prefix: "gitol", AccessKey: "test-access", SecretKey: "test-secret"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("two S3 connections pointing at the same bucket/prefix must be rejected")
	}

	// Same endpoint with a different prefix, bucket or type is a distinct root.
	cfg = config.Default()
	cfg.Storages = []config.StorageConfig{
		{ID: "s31", Type: "s3", Endpoint: "https://s3.example.com", Region: "us-east-1", Bucket: "bucket", Prefix: "a", AccessKey: "test-access", SecretKey: "test-secret"},
		{ID: "s32", Type: "s3", Endpoint: "https://s3.example.com", Region: "us-east-1", Bucket: "bucket", Prefix: "b", AccessKey: "test-access", SecretKey: "test-secret"},
		{ID: "dav1", Type: "webdav", URL: "https://dav.example.com/a"},
		{ID: "dav2", Type: "webdav", URL: "https://dav.example.com/b"},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("distinct roots rejected: %v", err)
	}
}
