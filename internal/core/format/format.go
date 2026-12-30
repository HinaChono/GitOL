// Package format defines the GitOL flat cloud storage format: repository state,
// snapshot metadata, flat tree indexes, blob/object key layout and validation.
package format

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrUnsupportedFormatVersion marks objects written by a newer format version.
var ErrUnsupportedFormatVersion = errors.New("unsupported format_version")

const (
	FormatVersion = 2

	SchemaManifest = "gitol.manifest"
	SchemaState    = "gitol.state"
	SchemaSnapshot = "gitol.snapshot"
	SchemaTree     = "gitol.tree"

	ReasonPush    = "push"
	ReasonRestore = "restore"
	ReasonWeb     = "web"
)

// Manifest is the immutable storage-root manifest (.gitol/manifest.json).
// Storage roots are no longer bound to an owner; ownership is per repository.
type Manifest struct {
	Schema        string    `json:"schema"`
	FormatVersion int       `json:"format_version"`
	CreatedAt     time.Time `json:"created_at"`
}

// Lock is the inline write lease stored in state.json (CAS mode).
type Lock struct {
	Owner      string    `json:"owner"`
	Purpose    string    `json:"purpose"`
	AcquiredAt time.Time `json:"acquired_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// State is the single mutable object repos/<name>/state.json.
type State struct {
	Schema        string    `json:"schema"`
	FormatVersion int       `json:"format_version"`
	RepoID        string    `json:"repo_id"`
	Owner         string    `json:"owner"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	DefaultBranch string    `json:"default_branch"`
	ObjectFormat  string    `json:"object_format"`
	CreatedAt     time.Time `json:"created_at"`
	Generation    int       `json:"generation"`
	Snapshot      *string   `json:"snapshot"`
	UpdatedAt     time.Time `json:"updated_at"`
	Lock          *Lock     `json:"lock"`
}

// Snapshot is an immutable commit record. Refs maps full ref names
// (refs/heads/*, refs/tags/*) to Git object IDs; RefCommits maps each ref to
// its peeled commit OID and CommitTrees maps commit OIDs to root tree OIDs.
// Git objects live in blobs/<oid> (raw blob content) and objects/<oid>
// (loose Git objects for commits, trees and tags) under the repository prefix.
type Snapshot struct {
	Schema        string            `json:"schema"`
	FormatVersion int               `json:"format_version"`
	Generation    int               `json:"generation"`
	Parent        *string           `json:"parent"`
	CreatedAt     time.Time         `json:"created_at"`
	Writer        string            `json:"writer"`
	Reason        string            `json:"reason"`
	Refs          map[string]string `json:"refs"`
	RefCommits    map[string]string `json:"ref_commits,omitempty"`
	CommitTrees   map[string]string `json:"commit_trees,omitempty"`
	Objects       []ObjectRef       `json:"objects,omitempty"`
	Blobs         []BlobRef         `json:"blobs,omitempty"`
}

// ObjectRef describes a non-blob Git object stored as a loose object at objects/<oid>.
type ObjectRef struct {
	OID  string `json:"oid"`
	Type string `json:"type"` // commit, tree or tag
	Size int64  `json:"size"` // raw content size
}

// BlobRef describes a blob stored as raw content at blobs/<oid>.
type BlobRef struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

// TreeIndexEntry describes one file (or submodule) in a recursive tree index.
type TreeIndexEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"` // blob or commit (gitlink)
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

// TreeIndex is the flat recursive file listing of a Git tree object.
type TreeIndex struct {
	Schema        string           `json:"schema"`
	FormatVersion int              `json:"format_version"`
	Tree          string           `json:"tree"`
	Entries       []TreeIndexEntry `json:"entries"`
}

var repoIDRe = regexp.MustCompile(`^[a-z0-9]{8,32}$`)

// Marshal encodes v as compact JSON with a trailing newline.
func Marshal(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Unmarshal decodes JSON (unknown fields are ignored for forward compatibility).
func Unmarshal(data []byte, v any) error {
	return json.Unmarshal(data, v)
}

func normalizeTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

// NewManifest creates a root manifest (no owner binding).
func NewManifest(now time.Time) Manifest {
	return Manifest{Schema: SchemaManifest, FormatVersion: FormatVersion, CreatedAt: normalizeTime(now)}
}

// NewRepoID generates a random repository identifier shared by all cloud copies.
func NewRepoID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// NewState creates an initial empty repository state (generation 0, snapshot null).
func NewState(repoID, owner, name, description, defaultBranch, objectFormat string, now time.Time) State {
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	if objectFormat == "" {
		objectFormat = ObjectFormatSHA1
	}
	ts := normalizeTime(now)
	return State{
		Schema: SchemaState, FormatVersion: FormatVersion, RepoID: repoID, Owner: owner, Name: name,
		Description: description, DefaultBranch: defaultBranch, ObjectFormat: objectFormat,
		CreatedAt: ts, Generation: 0, Snapshot: nil, UpdatedAt: ts, Lock: nil,
	}
}

// RepoPrefix returns "repos/<name>/".
func RepoPrefix(name string) string { return "repos/" + name + "/" }

// StateKey returns "repos/<name>/state.json".
func StateKey(name string) string { return RepoPrefix(name) + "state.json" }

// SnapshotKey returns the full storage key for a snapshot relative path.
func SnapshotKey(name, rel string) string { return RepoPrefix(name) + rel }

// TreeKey returns "repos/<name>/trees/<treeOID>.json".
func TreeKey(name, treeOID string) string { return RepoPrefix(name) + "trees/" + treeOID + ".json" }

// BlobKey returns "repos/<name>/blobs/<oid>".
func BlobKey(name, oid string) string { return RepoPrefix(name) + "blobs/" + oid }

// ObjectKey returns "repos/<name>/objects/<oid>".
func ObjectKey(name, oid string) string { return RepoPrefix(name) + "objects/" + oid }

func ValidateManifest(m *Manifest) error {
	if m == nil {
		return fmt.Errorf("manifest is nil")
	}
	if m.Schema != SchemaManifest {
		return fmt.Errorf("manifest schema %q is invalid", m.Schema)
	}
	if m.FormatVersion != FormatVersion {
		return fmt.Errorf("%w: manifest format_version %d", ErrUnsupportedFormatVersion, m.FormatVersion)
	}
	if m.CreatedAt.IsZero() {
		return fmt.Errorf("manifest created_at is missing")
	}
	return nil
}

func validateLock(l *Lock) error {
	if l == nil {
		return nil
	}
	if err := ValidateLockOwner(l.Owner); err != nil {
		return err
	}
	switch l.Purpose {
	case "push", "web", "restore", "meta", "delete", "gc":
	default:
		return fmt.Errorf("invalid lock purpose %q", l.Purpose)
	}
	if l.AcquiredAt.IsZero() || l.ExpiresAt.IsZero() {
		return fmt.Errorf("lock timestamps must not be zero")
	}
	if !l.ExpiresAt.After(l.AcquiredAt) {
		return fmt.Errorf("lock expires_at must be after acquired_at")
	}
	return nil
}

// ValidateRepoID validates a repository identifier.
func ValidateRepoID(id string) error {
	if !repoIDRe.MatchString(id) {
		return fmt.Errorf("invalid repo_id %q", id)
	}
	return nil
}

// ValidateState validates metadata, object format, generation/snapshot pairing and lock.
func ValidateState(s *State) error {
	if s == nil {
		return fmt.Errorf("state is nil")
	}
	if s.Schema != SchemaState {
		return fmt.Errorf("state schema %q is invalid", s.Schema)
	}
	if s.FormatVersion != FormatVersion {
		return fmt.Errorf("%w: state format_version %d", ErrUnsupportedFormatVersion, s.FormatVersion)
	}
	if err := ValidateRepoID(s.RepoID); err != nil {
		return fmt.Errorf("state.repo_id: %w", err)
	}
	if err := ValidateOwner(s.Owner); err != nil {
		return fmt.Errorf("state.owner: %w", err)
	}
	if err := ValidateRepoName(s.Name); err != nil {
		return fmt.Errorf("state.name: %w", err)
	}
	if err := ValidateDescription(s.Description); err != nil {
		return fmt.Errorf("state.description: %w", err)
	}
	if err := ValidateDefaultBranch(s.DefaultBranch); err != nil {
		return fmt.Errorf("state.default_branch: %w", err)
	}
	if !ValidObjectFormat(s.ObjectFormat) {
		return fmt.Errorf("state.object_format %q is invalid", s.ObjectFormat)
	}
	if s.CreatedAt.IsZero() || s.UpdatedAt.IsZero() {
		return fmt.Errorf("state timestamps must not be zero")
	}
	if s.Generation < 0 {
		return fmt.Errorf("state.generation must be >= 0")
	}
	if s.Generation == 0 {
		if s.Snapshot != nil {
			return fmt.Errorf("state.generation 0 must have snapshot null")
		}
	} else {
		if s.Snapshot == nil {
			return fmt.Errorf("state.generation %d must reference a snapshot", s.Generation)
		}
		gen, err := ParseSnapshotPath(*s.Snapshot)
		if err != nil {
			return fmt.Errorf("state.snapshot: %w", err)
		}
		if gen != s.Generation {
			return fmt.Errorf("state snapshot generation %d does not match state generation %d", gen, s.Generation)
		}
	}
	if err := validateLock(s.Lock); err != nil {
		return fmt.Errorf("state.lock: %w", err)
	}
	return nil
}

// ValidateSnapshot validates schema, generation, parent relation, refs and reason.
func ValidateSnapshot(s *Snapshot) error {
	if s == nil {
		return fmt.Errorf("snapshot is nil")
	}
	if s.Schema != SchemaSnapshot {
		return fmt.Errorf("snapshot schema %q is invalid", s.Schema)
	}
	if s.FormatVersion != FormatVersion {
		return fmt.Errorf("%w: snapshot format_version %d", ErrUnsupportedFormatVersion, s.FormatVersion)
	}
	if s.Generation < 1 {
		return fmt.Errorf("snapshot generation must be >= 1")
	}
	if s.Writer == "" || len(s.Writer) > 160 {
		return fmt.Errorf("snapshot writer is invalid")
	}
	if s.CreatedAt.IsZero() {
		return fmt.Errorf("snapshot created_at is missing")
	}
	switch s.Reason {
	case ReasonPush, ReasonRestore, ReasonWeb:
	default:
		return fmt.Errorf("snapshot reason %q is invalid", s.Reason)
	}
	if s.Parent != nil {
		pg, err := ParseSnapshotPath(*s.Parent)
		if err != nil {
			return fmt.Errorf("snapshot parent: %w", err)
		}
		if pg != s.Generation-1 {
			return fmt.Errorf("snapshot parent generation %d must be %d", pg, s.Generation-1)
		}
	} else if s.Generation != 1 {
		return fmt.Errorf("only generation 1 may have a null parent")
	}
	for ref, oid := range s.Refs {
		if err := ValidateRefName(ref); err != nil {
			return fmt.Errorf("snapshot ref %q: %w", ref, err)
		}
		if err := ValidateOID(oid); err != nil {
			return fmt.Errorf("snapshot ref %q oid: %v", ref, oid)
		}
	}
	for ref, oid := range s.RefCommits {
		if _, ok := s.Refs[ref]; !ok {
			return fmt.Errorf("snapshot ref_commits %q has no matching ref", ref)
		}
		if err := ValidateOID(oid); err != nil {
			return fmt.Errorf("snapshot ref_commits %q: %w", ref, err)
		}
	}
	for commit, tree := range s.CommitTrees {
		if err := ValidateOID(commit); err != nil {
			return fmt.Errorf("snapshot commit_trees key: %w", err)
		}
		if err := ValidateOID(tree); err != nil {
			return fmt.Errorf("snapshot commit_trees tree: %w", err)
		}
	}
	seenObj := map[string]bool{}
	for _, o := range s.Objects {
		if err := ValidateOID(o.OID); err != nil {
			return fmt.Errorf("snapshot object oid: %w", err)
		}
		switch o.Type {
		case "commit", "tree", "tag":
		default:
			return fmt.Errorf("snapshot object %s type %q is invalid", o.OID, o.Type)
		}
		if o.Size < 0 {
			return fmt.Errorf("snapshot object %s size is negative", o.OID)
		}
		if seenObj[o.OID] {
			return fmt.Errorf("snapshot object %s is duplicated", o.OID)
		}
		seenObj[o.OID] = true
	}
	seenBlob := map[string]bool{}
	for _, b := range s.Blobs {
		if err := ValidateOID(b.OID); err != nil {
			return fmt.Errorf("snapshot blob oid: %w", err)
		}
		if b.Size < 0 {
			return fmt.Errorf("snapshot blob %s size is negative", b.OID)
		}
		if seenBlob[b.OID] {
			return fmt.Errorf("snapshot blob %s is duplicated", b.OID)
		}
		seenBlob[b.OID] = true
	}
	return nil
}

// ValidateSnapshotObjectFormat validates snapshot and ensures OIDs match objectFormat.
func ValidateSnapshotObjectFormat(s *Snapshot, objectFormat string) error {
	if err := ValidateSnapshot(s); err != nil {
		return err
	}
	for ref, oid := range s.Refs {
		if err := ValidateOIDForFormat(oid, objectFormat); err != nil {
			return fmt.Errorf("snapshot ref %q: %w", ref, err)
		}
	}
	for ref, oid := range s.RefCommits {
		if err := ValidateOIDForFormat(oid, objectFormat); err != nil {
			return fmt.Errorf("snapshot ref_commits %q: %w", ref, err)
		}
	}
	for commit, tree := range s.CommitTrees {
		if err := ValidateOIDForFormat(commit, objectFormat); err != nil {
			return fmt.Errorf("snapshot commit_trees key %q: %w", commit, err)
		}
		if err := ValidateOIDForFormat(tree, objectFormat); err != nil {
			return fmt.Errorf("snapshot commit_trees tree %q: %w", tree, err)
		}
	}
	for _, o := range s.Objects {
		if err := ValidateOIDForFormat(o.OID, objectFormat); err != nil {
			return fmt.Errorf("snapshot object %q: %w", o.OID, err)
		}
	}
	for _, b := range s.Blobs {
		if err := ValidateOIDForFormat(b.OID, objectFormat); err != nil {
			return fmt.Errorf("snapshot blob %q: %w", b.OID, err)
		}
	}
	return nil
}

// ValidateTreeIndex validates a flat tree index object.
func ValidateTreeIndex(t *TreeIndex) error {
	if t == nil {
		return fmt.Errorf("tree index is nil")
	}
	if t.Schema != SchemaTree {
		return fmt.Errorf("tree index schema %q is invalid", t.Schema)
	}
	if t.FormatVersion != FormatVersion {
		return fmt.Errorf("%w: tree index format_version %d", ErrUnsupportedFormatVersion, t.FormatVersion)
	}
	if t.Tree == "" || !hexRe.MatchString(t.Tree) || (len(t.Tree) != 40 && len(t.Tree) != 64) {
		return fmt.Errorf("tree index tree oid %q is invalid", t.Tree)
	}
	seen := map[string]bool{}
	for _, e := range t.Entries {
		if _, err := CleanTreePath(e.Path); err != nil {
			return fmt.Errorf("tree entry path %q: %w", e.Path, err)
		}
		if seen[e.Path] {
			return fmt.Errorf("tree entry path %q is duplicated", e.Path)
		}
		seen[e.Path] = true
		switch e.Type {
		case "blob", "commit":
		default:
			return fmt.Errorf("tree entry %q type %q is invalid", e.Path, e.Type)
		}
		switch e.Mode {
		case "100644", "100755", "120000", "160000":
		default:
			return fmt.Errorf("tree entry %q mode %q is invalid", e.Path, e.Mode)
		}
		if err := ValidateOID(e.OID); err != nil {
			return fmt.Errorf("tree entry %q oid: %w", e.Path, err)
		}
		if e.Size < 0 {
			return fmt.Errorf("tree entry %q size is negative", e.Path)
		}
	}
	return nil
}

// CleanTreePath normalizes and validates a repository-relative file path.
func CleanTreePath(p string) (string, error) {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "\\") {
		return "", fmt.Errorf("invalid path")
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid path segment")
		}
		if strings.ContainsRune(seg, 0) {
			return "", fmt.Errorf("invalid path")
		}
		out = append(out, seg)
	}
	return strings.Join(out, "/"), nil
}

// SnapshotRelPath builds a snapshot relative path for a generation and 8-hex random suffix.
func SnapshotRelPath(gen int, randHex string) string {
	return fmt.Sprintf("snapshots/%06d-%s.json", gen, randHex)
}

// NewSnapshotPath generates a random snapshot path for generation gen.
func NewSnapshotPath(gen int) (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return SnapshotRelPath(gen, hex.EncodeToString(b)), nil
}

var snapshotPathRe = regexp.MustCompile(`^snapshots/([0-9]{6,})-([0-9a-f]{8})\.json$`)

// ParseSnapshotPath validates a snapshot relative path and returns its generation.
func ParseSnapshotPath(path string) (int, error) {
	m := snapshotPathRe.FindStringSubmatch(path)
	if m == nil {
		return 0, fmt.Errorf("invalid snapshot path %q", path)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid snapshot path generation %q", path)
	}
	return n, nil
}

// SnapshotRefsEqual reports whether two ref maps are identical.
func SnapshotRefsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// RefsFromList copies a refs map.
func RefsFromList(pairs map[string]string) map[string]string {
	out := make(map[string]string, len(pairs))
	for k, v := range pairs {
		out[k] = v
	}
	return out
}

// ParseRefShortName extracts the short name from refs/heads/<name> or refs/tags/<name>.
func ParseRefShortName(ref string) (kind, name string, err error) {
	if strings.HasPrefix(ref, "refs/heads/") {
		return "branch", strings.TrimPrefix(ref, "refs/heads/"), nil
	}
	if strings.HasPrefix(ref, "refs/tags/") {
		return "tag", strings.TrimPrefix(ref, "refs/tags/"), nil
	}
	return "", "", fmt.Errorf("unsupported ref %q", ref)
}

// SortedPaths returns map keys sorted (helper for deterministic serialization).
func SortedPaths(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TreeOIDs returns the sorted unique root tree OIDs that need tree indexes for
// a snapshot (one for each reachable commit).
func (s *Snapshot) TreeOIDs() []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(s.CommitTrees))
	for _, tree := range s.CommitTrees {
		if !seen[tree] {
			seen[tree] = true
			out = append(out, tree)
		}
	}
	sort.Strings(out)
	return out
}

// SnapshotContentEqual compares the committed content of two snapshots
// ignoring generation, parent and timestamps.
func SnapshotContentEqual(a, b *Snapshot) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if !SnapshotRefsEqual(a.Refs, b.Refs) || !SnapshotRefsEqual(a.RefCommits, b.RefCommits) || !SnapshotRefsEqual(a.CommitTrees, b.CommitTrees) {
		return false
	}
	if len(a.Objects) != len(b.Objects) || len(a.Blobs) != len(b.Blobs) {
		return false
	}
	for i := range a.Objects {
		if a.Objects[i] != b.Objects[i] {
			return false
		}
	}
	for i := range a.Blobs {
		if a.Blobs[i] != b.Blobs[i] {
			return false
		}
	}
	return true
}
