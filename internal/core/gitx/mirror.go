package gitx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/HinaChono/GitOL/internal/core/format"
)

var mirrorConfig = [][2]string{
	{"gc.auto", "0"},
	{"maintenance.auto", "false"},
	{"receive.autogc", "false"},
	{"core.logAllRefUpdates", "false"},
	{"receive.denyNonFastForwards", "false"},
	{"receive.denyDeletes", "false"},
	{"uploadpack.allowFilter", "true"},
	{"uploadpack.allowRefInWant", "true"},
	{"receive.unpackLimit", "2147483647"},
	{"transfer.unpackLimit", "2147483647"},
}

// InitMirror creates a bare mirror repository with GitOL's enforced config.
func InitMirror(ctx context.Context, r *Runner, dir, objectFormat, defaultBranch, hooksDir string) error {
	if !format.ValidObjectFormat(objectFormat) {
		return fmt.Errorf("invalid object format %q", objectFormat)
	}
	if err := format.ValidateDefaultBranch(defaultBranch); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	if _, _, err := r.Run(ctx, filepath.Dir(dir), "init", "--bare", "--quiet", "--object-format="+objectFormat, "--initial-branch="+defaultBranch, dir); err != nil {
		return err
	}
	return EnforceMirrorConfig(ctx, r, dir, defaultBranch, hooksDir)
}

// EnforceMirrorConfig writes the mandatory local config keys and hooks path.
func EnforceMirrorConfig(ctx context.Context, r *Runner, dir, defaultBranch, hooksDir string) error {
	if err := format.ValidateDefaultBranch(defaultBranch); err != nil {
		return err
	}
	absHooks, err := filepath.Abs(hooksDir)
	if err != nil {
		return err
	}
	cfg := append([][2]string(nil), mirrorConfig...)
	cfg = append(cfg, [2]string{"core.hooksPath", filepath.ToSlash(absHooks)})
	for _, kv := range cfg {
		if _, _, err := r.Run(ctx, dir, "config", "--local", "--replace-all", kv[0], kv[1]); err != nil {
			return fmt.Errorf("configure mirror %s: %w", kv[0], err)
		}
	}
	return SetHeadSymbolic(ctx, r, dir, defaultBranch)
}

// SetHeadSymbolic points HEAD at refs/heads/<defaultBranch>.
func SetHeadSymbolic(ctx context.Context, r *Runner, dir, defaultBranch string) error {
	if err := format.ValidateDefaultBranch(defaultBranch); err != nil {
		return err
	}
	if _, _, err := r.Run(ctx, dir, "symbolic-ref", "HEAD", "refs/heads/"+defaultBranch); err != nil {
		return err
	}
	return nil
}

// HeadSymbolic returns the symbolic target of HEAD (e.g. refs/heads/main).
func HeadSymbolic(ctx context.Context, r *Runner, dir string) (string, error) {
	out, _, err := r.Run(ctx, dir, "symbolic-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ListMirrorRefs returns refs/heads/* and refs/tags/* with their OIDs.
func ListMirrorRefs(ctx context.Context, r *Runner, dir string) (map[string]string, error) {
	out, _, err := r.Run(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", "refs/tags")
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("unexpected for-each-ref line %q", line)
		}
		refs[fields[1]] = fields[0]
	}
	return refs, nil
}

// RefsHash computes a stable SHA-256 hex digest over mirror refs.
func RefsHash(ctx context.Context, r *Runner, dir string) (string, error) {
	refs, err := ListMirrorRefs(ctx, r, dir)
	if err != nil {
		return "", err
	}
	return HashRefs(refs), nil
}

// HashRefs returns SHA-256 hex over sorted "ref\x00oid\n" pairs.
func HashRefs(refs map[string]string) string {
	keys := make([]string, 0, len(refs))
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(refs[k]))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SyncRefs atomically aligns mirror refs to desired and sets HEAD symbolic.
func SyncRefs(ctx context.Context, r *Runner, dir string, desired map[string]string, defaultBranch string) error {
	if err := format.ValidateDefaultBranch(defaultBranch); err != nil {
		return err
	}
	current, err := ListMirrorRefs(ctx, r, dir)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("start\n")
	changed := false
	refs := make([]string, 0, len(current)+len(desired))
	seen := map[string]bool{}
	for k := range current {
		refs = append(refs, k)
		seen[k] = true
	}
	for k := range desired {
		if !seen[k] {
			refs = append(refs, k)
		}
	}
	sort.Strings(refs)
	for _, ref := range refs {
		if err := format.ValidateRefName(ref); err != nil {
			return fmt.Errorf("desired ref %q: %w", ref, err)
		}
		old, hasOld := current[ref]
		newOID, hasNew := desired[ref]
		if hasNew {
			if err := format.ValidateOID(newOID); err != nil {
				return fmt.Errorf("desired ref %q: %w", ref, err)
			}
		}
		switch {
		case hasOld && !hasNew:
			fmt.Fprintf(&b, "delete %s %s\n", ref, old)
			changed = true
		case !hasOld && hasNew:
			fmt.Fprintf(&b, "update %s %s\n", ref, newOID)
			changed = true
		case hasOld && hasNew && old != newOID:
			fmt.Fprintf(&b, "update %s %s %s\n", ref, newOID, old)
			changed = true
		}
	}
	if changed {
		b.WriteString("prepare\ncommit\n")
		if _, _, err := r.RunInputCapture(ctx, dir, strings.NewReader(b.String()), "update-ref", "--stdin"); err != nil {
			return err
		}
	}
	return SetHeadSymbolic(ctx, r, dir, defaultBranch)
}

// ValidateRefs checks refs map for allowed names and valid hex OIDs.
func ValidateRefs(refs map[string]string) error {
	for ref, oid := range refs {
		if err := format.ValidateRefName(ref); err != nil {
			return err
		}
		if err := format.ValidateOID(oid); err != nil {
			return fmt.Errorf("ref %s: %w", ref, err)
		}
	}
	return nil
}

// IsValidMirror reports whether dir looks like a readable git repository.
func IsValidMirror(ctx context.Context, r *Runner, dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil || st.IsDir() {
		return false
	}
	_, _, err := r.Run(ctx, dir, "rev-parse", "--git-dir")
	return err == nil
}
