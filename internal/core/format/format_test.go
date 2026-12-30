package format

import (
	"context"
	"strings"
	"testing"
	"time"
)

func validOID(c byte) string { return strings.Repeat(string(c), 40) }

func TestManifestAndStateV2(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := NewManifest(now)
	if err := ValidateManifest(&m); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	if strings.Contains(string(mustMarshal(t, m)), "owner") {
		t.Fatalf("manifest must not bind owner: %s", mustMarshal(t, m))
	}
	m.FormatVersion = FormatVersion + 1
	if err := ValidateManifest(&m); err == nil {
		t.Fatal("future manifest accepted")
	}
	id, err := NewRepoID()
	if err != nil || ValidateRepoID(id) != nil {
		t.Fatalf("repo id %q: %v", id, err)
	}
	st := NewState(id, "alice", "demo", "desc", "main", "sha1", now)
	if err := ValidateState(&st); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}
	st.Owner = "Bob!"
	if err := ValidateState(&st); err == nil {
		t.Fatal("invalid owner accepted")
	}
	st = NewState(id, "alice", "demo", "desc", "main", "sha1", now)
	st.RepoID = "short"
	if err := ValidateState(&st); err == nil {
		t.Fatal("invalid repo id accepted")
	}
	st = NewState(id, "alice", "demo", "desc", "main", "sha1", now)
	sp := SnapshotRelPath(1, "a1b2c3d4")
	st.Generation = 1
	st.Snapshot = &sp
	if err := ValidateState(&st); err != nil {
		t.Fatalf("state with snapshot rejected: %v", err)
	}
	if _, err := ParseSnapshotPath("snapshots/000001-zzzzzzzz.json"); err == nil {
		t.Fatal("invalid snapshot path accepted")
	}
}

func TestSnapshotV2FlatInventory(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	snap := &Snapshot{
		Schema: SchemaSnapshot, FormatVersion: FormatVersion, Generation: 1, CreatedAt: now,
		Writer: "inst_test", Reason: ReasonPush,
		Refs:        map[string]string{"refs/heads/main": validOID('a')},
		RefCommits:  map[string]string{"refs/heads/main": validOID('a')},
		CommitTrees: map[string]string{validOID('a'): validOID('b')},
		Objects:     []ObjectRef{{OID: validOID('a'), Type: "commit", Size: 123}, {OID: validOID('b'), Type: "tree", Size: 45}},
		Blobs:       []BlobRef{{OID: validOID('c'), Size: 7}},
	}
	if err := ValidateSnapshotObjectFormat(snap, ObjectFormatSHA1); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
	if err := ValidateSnapshotObjectFormat(snap, ObjectFormatSHA256); err == nil {
		t.Fatal("sha1 snapshot accepted as sha256")
	}
	bad := *snap
	bad.Objects = append(append([]ObjectRef(nil), snap.Objects...), ObjectRef{OID: validOID('a'), Type: "commit"})
	if err := ValidateSnapshot(&bad); err == nil {
		t.Fatal("duplicate object accepted")
	}
	bad = *snap
	bad.Objects = []ObjectRef{{OID: validOID('a'), Type: "blob"}}
	if err := ValidateSnapshot(&bad); err == nil {
		t.Fatal("blob in objects accepted")
	}
	bad = *snap
	bad.Blobs = []BlobRef{{OID: validOID('c'), Size: -1}}
	if err := ValidateSnapshot(&bad); err == nil {
		t.Fatal("negative blob size accepted")
	}
	bad = *snap
	bad.CommitTrees = map[string]string{validOID('a'): "not-an-oid"}
	if err := ValidateSnapshot(&bad); err == nil {
		t.Fatal("invalid commit tree accepted")
	}
	if got := snap.TreeOIDs(); len(got) != 1 || got[0] != validOID('b') {
		t.Fatalf("TreeOIDs = %v", got)
	}
	cp := *snap
	if !SnapshotContentEqual(snap, &cp) {
		t.Fatal("equal snapshot content not equal")
	}
	cp.Refs = map[string]string{"refs/heads/main": validOID('d')}
	if SnapshotContentEqual(snap, &cp) {
		t.Fatal("different refs reported equal")
	}
}

func TestTreeIndexValidationAndPaths(t *testing.T) {
	idx := &TreeIndex{Schema: SchemaTree, FormatVersion: FormatVersion, Tree: validOID('b'), Entries: []TreeIndexEntry{
		{Path: "README.md", Mode: "100644", Type: "blob", OID: validOID('c'), Size: 12},
		{Path: "docs/guide.md", Mode: "100644", Type: "blob", OID: validOID('d'), Size: 34},
		{Path: "sub", Mode: "160000", Type: "commit", OID: validOID('e')},
	}}
	if err := ValidateTreeIndex(idx); err != nil {
		t.Fatalf("valid tree index rejected: %v", err)
	}
	idx.Entries = append(idx.Entries, idx.Entries[0])
	if err := ValidateTreeIndex(idx); err == nil {
		t.Fatal("duplicate path accepted")
	}
	idx.Entries = []TreeIndexEntry{{Path: "../escape", Mode: "100644", Type: "blob", OID: validOID('c')}}
	if err := ValidateTreeIndex(idx); err == nil {
		t.Fatal("escaping path accepted")
	}
	if _, err := CleanTreePath("a//b"); err == nil {
		t.Fatal("empty segment accepted")
	}
	if err := ValidateRefName("refs/remotes/main"); err == nil {
		t.Fatal("unsupported ref accepted")
	}
	if _, _, err := ParseRefShortName("refs/heads/feature/x"); err != nil {
		t.Fatal(err)
	}
}

func TestChainRetention(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	state := &State{Generation: 2, Snapshot: ptr("snapshots/000002-aaaaaaaa.json")}
	objs := map[string]*Snapshot{
		"snapshots/000002-aaaaaaaa.json": {Schema: SchemaSnapshot, FormatVersion: FormatVersion, Generation: 2, Parent: ptr("snapshots/000001-bbbbbbbb.json"), CreatedAt: now, Writer: "i", Reason: ReasonPush, Refs: map[string]string{}},
		"snapshots/000001-bbbbbbbb.json": {Schema: SchemaSnapshot, FormatVersion: FormatVersion, Generation: 1, CreatedAt: now, Writer: "i", Reason: ReasonPush, Refs: map[string]string{}},
	}
	chain, err := WalkChain(context.Background(), state, func(_ context.Context, p string) (*Snapshot, error) { return objs[p], nil })
	if err != nil || len(chain) != 2 {
		t.Fatalf("chain = %d, %v", len(chain), err)
	}
	ret := Retained(chain, now)
	if len(ret) != 2 {
		t.Fatalf("retained = %v", ret)
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ptr(s string) *string { return &s }
