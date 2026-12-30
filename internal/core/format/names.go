// Package format defines the GitOL flat cloud storage format: names, state,
// snapshots, the committed snapshot chain and retention rules.
package format

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	ObjectFormatSHA1   = "sha1"
	ObjectFormatSHA256 = "sha256"
	MaxDescriptionLen  = 500
)

var (
	ownerRe        = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?$`)
	repoNameRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
	storageIDRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	hexRe          = regexp.MustCompile(`^[0-9a-f]+$`)
	reservedOwners = map[string]bool{
		"api": true, "ui": true, "healthz": true, "readyz": true, "assets": true,
	}
)

// ValidObjectFormat reports whether f is a supported object format.
func ValidObjectFormat(f string) bool {
	return f == ObjectFormatSHA1 || f == ObjectFormatSHA256
}

func ValidateOwner(owner string) error {
	if !ownerRe.MatchString(owner) {
		return fmt.Errorf("invalid owner %q", owner)
	}
	if reservedOwners[owner] {
		return fmt.Errorf("owner %q is reserved", owner)
	}
	return nil
}

func ValidateRepoName(name string) error {
	if !repoNameRe.MatchString(name) {
		return fmt.Errorf("invalid repository name %q", name)
	}
	if name == "." || name == ".." || strings.Contains(name, "..") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".git") {
		return fmt.Errorf("invalid repository name %q", name)
	}
	if len(name) > 100 {
		return fmt.Errorf("repository name too long")
	}
	return nil
}

func ValidateStorageID(id string) error {
	if !storageIDRe.MatchString(id) {
		return fmt.Errorf("invalid storage id %q", id)
	}
	return nil
}

func ValidateDescription(desc string) error {
	if !utf8.ValidString(desc) {
		return fmt.Errorf("description must be valid UTF-8")
	}
	if utf8.RuneCountInString(desc) > MaxDescriptionLen {
		return fmt.Errorf("description too long (max %d characters)", MaxDescriptionLen)
	}
	return nil
}

// validateRefPath checks ref path syntax following git check-ref-format rules.
func validateRefPath(path string) error {
	if path == "" || strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") {
		return fmt.Errorf("invalid ref path %q", path)
	}
	if strings.Contains(path, "//") || strings.Contains(path, "..") || strings.Contains(path, "@{") {
		return fmt.Errorf("invalid ref path %q", path)
	}
	if path == "@" {
		return fmt.Errorf("invalid ref path %q", path)
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			return fmt.Errorf("invalid character in ref path %q", path)
		}
	}
	if strings.HasSuffix(path, ".") {
		return fmt.Errorf("ref path must not end with dot: %q", path)
	}
	for _, comp := range strings.Split(path, "/") {
		if comp == "" || strings.HasPrefix(comp, ".") || strings.HasSuffix(comp, ".lock") {
			return fmt.Errorf("invalid ref component %q", comp)
		}
	}
	if len(path) > 255 {
		return fmt.Errorf("ref path too long")
	}
	return nil
}

// ValidateDefaultBranch validates a short branch name (no refs/heads/ prefix).
func ValidateDefaultBranch(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "refs/") {
		return fmt.Errorf("invalid branch name %q", name)
	}
	if strings.Contains(name, "/") {
		// branch short names may contain slashes (feature/x) with valid components
		return validateRefPath(name)
	}
	return validateRefPath(name)
}

// ValidateRefName validates a full ref name restricted to refs/heads/* and refs/tags/*.
func ValidateRefName(ref string) error {
	var rest string
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		rest = strings.TrimPrefix(ref, "refs/heads/")
	case strings.HasPrefix(ref, "refs/tags/"):
		rest = strings.TrimPrefix(ref, "refs/tags/")
	default:
		return fmt.Errorf("unsupported ref %q (only refs/heads/* and refs/tags/*)", ref)
	}
	if rest == "" {
		return fmt.Errorf("invalid ref %q", ref)
	}
	return validateRefPath(rest)
}

// ValidateOID checks that oid is a lowercase hex object id of a valid length.
func ValidateOID(oid string) error {
	if len(oid) != 40 && len(oid) != 64 {
		return fmt.Errorf("invalid object id length %d", len(oid))
	}
	if !hexRe.MatchString(oid) {
		return fmt.Errorf("invalid object id %q", oid)
	}
	return nil
}

// ValidateOIDForFormat checks the object id length matches the repository format.
func ValidateOIDForFormat(oid, objectFormat string) error {
	want := 40
	if objectFormat == ObjectFormatSHA256 {
		want = 64
	} else if objectFormat != ObjectFormatSHA1 {
		return fmt.Errorf("invalid object format %q", objectFormat)
	}
	if len(oid) != want {
		return fmt.Errorf("object id length %d does not match %s (want %d)", len(oid), objectFormat, want)
	}
	if !hexRe.MatchString(oid) {
		return fmt.Errorf("invalid object id %q", oid)
	}
	return nil
}

// ValidateLockOwner checks a lock owner token ("<instance-id>/<nonce>").
func ValidateLockOwner(owner string) error {
	if owner == "" || len(owner) > 160 || strings.ContainsAny(owner, " \t\r\n") {
		return fmt.Errorf("invalid lock owner %q", owner)
	}
	return nil
}
