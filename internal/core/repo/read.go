// Package repo provides Git read models (refs, trees, blobs, commits, diffs,
// archives) and mirror synchronization helpers on top of gitx.
package repo

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
)

var (
	ErrNotFound     = errors.New("not found in repository")
	ErrNotFile      = errors.New("path is not a file")
	ErrNotDirectory = errors.New("path is not a directory")
)

const (
	BlobPreviewLimit = 1 << 20
	DiffLimit        = 2 << 20
	MaxCommitsLimit  = 100
)

var hexOnlyRe = regexp.MustCompile(`^[0-9a-f]{4,64}$`)

// RefInfo describes a branch or tag.
type RefInfo struct {
	Name      string `json:"name"`
	Ref       string `json:"ref"`
	Commit    string `json:"commit"`
	TagOID    string `json:"tag_oid,omitempty"`
	Annotated bool   `json:"annotated,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Date      string `json:"date,omitempty"`
	IsDefault bool   `json:"is_default,omitempty"`
}

// ValidateRefInput validates a user-supplied ref expression (branch, tag, full ref or hex OID).
func ValidateRefInput(ref string) error {
	if ref == "" || len(ref) > 255 {
		return fmt.Errorf("invalid ref %q", ref)
	}
	if strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\x00\r\n") {
		return fmt.Errorf("invalid ref %q", ref)
	}
	if hexOnlyRe.MatchString(ref) {
		return nil
	}
	if strings.HasPrefix(ref, "refs/") {
		return format.ValidateRefName(ref)
	}
	if err := format.ValidateDefaultBranch(ref); err != nil {
		return fmt.Errorf("invalid ref %q: %w", ref, err)
	}
	return nil
}

// ResolveCommit resolves a ref expression to a full commit OID.
func ResolveCommit(ctx context.Context, r *gitx.Runner, dir, ref string) (string, error) {
	if err := ValidateRefInput(ref); err != nil {
		return "", err
	}
	target := ref
	if !strings.HasPrefix(ref, "refs/") && !hexOnlyRe.MatchString(ref) {
		// Short names prefer branches over tags. Without this, a tag named like a
		// branch (e.g. tag "main" next to branch "main") can shadow the branch
		// depending on Git's ambiguous-ref precedence.
		if _, _, herr := r.Run(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+ref+"^{commit}"); herr == nil {
			target = "refs/heads/" + ref
		}
	}
	out, _, err := r.Run(ctx, dir, "rev-parse", "--verify", "--quiet", target+"^{commit}")
	if err != nil {
		if ge, ok := err.(*gitx.Error); ok && (ge.Code == 1 || strings.Contains(ge.Stderr, "Needed a single revision")) {
			return "", fmt.Errorf("%w: ref %q", ErrNotFound, ref)
		}
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if err := format.ValidateOID(oid); err != nil {
		return "", fmt.Errorf("%w: ref %q is not a commit", ErrNotFound, ref)
	}
	return oid, nil
}

// ListRefs returns branches and tags as RefInfo slices.
func ListRefs(ctx context.Context, r *gitx.Runner, dir, defaultBranch string) (branches, tags []RefInfo, err error) {
	out, _, err := r.Run(ctx, dir, "for-each-ref",
		"--format=%(refname)%00%(objectname)%00%(objecttype)%00%(*objectname)%00%(*objecttype)%00%(creatordate:iso-strict)%00%(subject)",
		"refs/heads", "refs/tags")
	if err != nil {
		return nil, nil, err
	}
	branches, tags = []RefInfo{}, []RefInfo{}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\x00")
		if len(f) != 7 {
			return nil, nil, fmt.Errorf("unexpected for-each-ref record")
		}
		ref, oid, objType, peeledOID, peeledType, date, subject := f[0], f[1], f[2], f[3], f[4], f[5], f[6]
		info := RefInfo{Ref: ref, Subject: subject, Date: date}
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			info.Name = strings.TrimPrefix(ref, "refs/heads/")
			info.Commit = oid
			info.IsDefault = info.Name == defaultBranch
			branches = append(branches, info)
		case strings.HasPrefix(ref, "refs/tags/"):
			info.Name = strings.TrimPrefix(ref, "refs/tags/")
			if objType == "tag" {
				info.Annotated = true
				info.TagOID = oid
				if peeledType == "commit" {
					info.Commit = peeledOID
				} else if format.ValidateOID(peeledOID) == nil {
					info.Commit = peeledOID
				}
			} else {
				info.Commit = oid
			}
			tags = append(tags, info)
		}
	}
	sort.Slice(branches, func(i, j int) bool { return branches[i].Name < branches[j].Name })
	sort.Slice(tags, func(i, j int) bool { return tags[i].Name < tags[j].Name })
	return branches, tags, nil
}

// CleanRepoPath validates and normalizes a repository-relative path.
func CleanRepoPath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return "", fmt.Errorf("%w: invalid path %q", ErrNotFound, p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: invalid path %q", ErrNotFound, p)
		}
	}
	clean := path.Clean(p)
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("%w: invalid path %q", ErrNotFound, p)
	}
	return clean, nil
}

type lsEntry struct {
	mode string
	typ  string
	oid  string
	name string
	size int64
}

func parseLsTreeRecord(rec string) (lsEntry, error) {
	rec = strings.TrimPrefix(rec, "\n")
	tab := strings.IndexByte(rec, '\t')
	if tab < 0 {
		return lsEntry{}, fmt.Errorf("malformed ls-tree record %q", rec)
	}
	meta := strings.Fields(rec[:tab])
	if len(meta) < 3 {
		return lsEntry{}, fmt.Errorf("malformed ls-tree meta %q", rec[:tab])
	}
	e := lsEntry{mode: meta[0], typ: meta[1], oid: meta[2], name: rec[tab+1:]}
	if len(meta) >= 4 {
		if n, err := strconv.ParseInt(meta[3], 10, 64); err == nil {
			e.size = n
		}
	}
	return e, nil
}

func lookupPathEntry(ctx context.Context, r *gitx.Runner, dir, commit, cleanPath string) (lsEntry, error) {
	out, _, err := r.Run(ctx, dir, "ls-tree", "-z", commit, "--", cleanPath)
	if err != nil {
		return lsEntry{}, err
	}
	records := strings.Split(string(out), "\x00")
	for _, rec := range records {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		e, err := parseLsTreeRecord(rec)
		if err != nil {
			return lsEntry{}, err
		}
		// ls-tree -- <path> lists exact path (and possibly descendants? exact); use first exact match.
		if e.name == cleanPath || strings.HasPrefix(cleanPath, e.name+"/") {
			return e, nil
		}
	}
	return lsEntry{}, fmt.Errorf("%w: path %q", ErrNotFound, cleanPath)
}

// TreeEntry is one directory entry.
type TreeEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"`
	Mode string `json:"mode"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

// ListTree lists a directory at path in the given commit-ish ref.
func ListTree(ctx context.Context, r *gitx.Runner, dir, ref, p string) (commit string, entries []TreeEntry, err error) {
	cleanPath, err := CleanRepoPath(p)
	if err != nil {
		return "", nil, err
	}
	commit, err = ResolveCommit(ctx, r, dir, ref)
	if err != nil {
		return "", nil, err
	}
	if cleanPath != "" {
		e, err := lookupPathEntry(ctx, r, dir, commit, cleanPath)
		if err != nil {
			return commit, nil, err
		}
		if e.typ != "tree" {
			return commit, nil, ErrNotDirectory
		}
	}
	spec := commit
	if cleanPath != "" {
		spec = commit + ":" + cleanPath
	}
	out, _, err := r.Run(ctx, dir, "ls-tree", "-l", "-z", spec)
	if err != nil {
		return commit, nil, err
	}
	entries = []TreeEntry{}
	for _, rec := range strings.Split(string(out), "\x00") {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		e, err := parseLsTreeRecord(rec)
		if err != nil {
			return commit, nil, err
		}
		typ := "file"
		switch e.typ {
		case "tree":
			typ = "dir"
		case "blob":
			typ = "file"
		case "commit":
			typ = "commit"
		}
		ep := e.name
		if cleanPath != "" {
			ep = cleanPath + "/" + e.name
		}
		entries = append(entries, TreeEntry{Name: e.name, Path: ep, Type: typ, Mode: e.mode, OID: e.oid, Size: e.size})
	}
	return commit, entries, nil
}

// BlobResult is the preview/metadata for a file blob.
type BlobResult struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	OID       string `json:"oid"`
	Mode      string `json:"mode"`
	Size      int64  `json:"size"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	Content   string `json:"content,omitempty"`
}

func lookupBlob(ctx context.Context, r *gitx.Runner, dir, commit, cleanPath string) (lsEntry, error) {
	if cleanPath == "" {
		return lsEntry{}, fmt.Errorf("%w: empty path", ErrNotFound)
	}
	e, err := lookupPathEntry(ctx, r, dir, commit, cleanPath)
	if err != nil {
		return lsEntry{}, err
	}
	if e.typ == "tree" {
		return lsEntry{}, ErrNotFile
	}
	if e.typ != "blob" {
		return lsEntry{}, fmt.Errorf("%w: path %q is not a blob (%s)", ErrNotFile, cleanPath, e.typ)
	}
	return e, nil
}

// GetBlob returns metadata and a text preview when under previewLimit bytes.
func GetBlob(ctx context.Context, r *gitx.Runner, dir, ref, p string, previewLimit int) (BlobResult, error) {
	if previewLimit <= 0 {
		previewLimit = BlobPreviewLimit
	}
	cleanPath, err := CleanRepoPath(p)
	if err != nil {
		return BlobResult{}, err
	}
	commit, err := ResolveCommit(ctx, r, dir, ref)
	if err != nil {
		return BlobResult{}, err
	}
	e, err := lookupBlob(ctx, r, dir, commit, cleanPath)
	if err != nil {
		return BlobResult{}, err
	}
	res := BlobResult{Path: cleanPath, Name: path.Base(cleanPath), OID: e.oid, Mode: e.mode}
	sizeOut, _, err := r.Run(ctx, dir, "cat-file", "-s", e.oid)
	if err != nil {
		return BlobResult{}, err
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(sizeOut)), 10, 64)
	if err != nil {
		return BlobResult{}, err
	}
	res.Size = size
	if size > int64(previewLimit) {
		res.Truncated = true
		return res, nil
	}
	data, _, err := r.Run(ctx, dir, "cat-file", "blob", e.oid)
	if err != nil {
		return BlobResult{}, err
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		res.Binary = true
		return res, nil
	}
	res.Content = string(data)
	return res, nil
}

// ResolveBlob returns blob metadata (OID/size) for raw/download.
func ResolveBlob(ctx context.Context, r *gitx.Runner, dir, ref, p string) (BlobResult, error) {
	cleanPath, err := CleanRepoPath(p)
	if err != nil {
		return BlobResult{}, err
	}
	commit, err := ResolveCommit(ctx, r, dir, ref)
	if err != nil {
		return BlobResult{}, err
	}
	e, err := lookupBlob(ctx, r, dir, commit, cleanPath)
	if err != nil {
		return BlobResult{}, err
	}
	res := BlobResult{Path: cleanPath, Name: path.Base(cleanPath), OID: e.oid, Mode: e.mode}
	sizeOut, _, err := r.Run(ctx, dir, "cat-file", "-s", e.oid)
	if err == nil {
		if n, perr := strconv.ParseInt(strings.TrimSpace(string(sizeOut)), 10, 64); perr == nil {
			res.Size = n
		}
	}
	return res, nil
}

// WriteBlob streams the raw blob content to w.
func WriteBlob(ctx context.Context, r *gitx.Runner, dir, oid string, w io.Writer) error {
	if err := format.ValidateOID(oid); err != nil {
		return err
	}
	return r.RunInput(ctx, dir, nil, nil, w, nil, "cat-file", "blob", oid)
}

// CommitSummary is a compact commit representation.
type CommitSummary struct {
	SHA            string   `json:"sha"`
	ShortSHA       string   `json:"short_sha"`
	Subject        string   `json:"subject"`
	AuthorName     string   `json:"author_name"`
	AuthorEmail    string   `json:"author_email"`
	AuthorDate     string   `json:"author_date"`
	CommitterName  string   `json:"committer_name"`
	CommitterEmail string   `json:"committer_email"`
	CommitterDate  string   `json:"committer_date"`
	Parents        []string `json:"parents"`
	Body           string   `json:"body,omitempty"`
}

const commitFormat = "--format=format:%H%x00%h%x00%an%x00%ae%x00%aI%x00%cn%x00%ce%x00%cI%x00%P%x00%s%x00%b%x1e"

func parseCommitRecords(out string) ([]CommitSummary, error) {
	chunks := strings.Split(out, "\x1e")
	res := make([]CommitSummary, 0, len(chunks))
	for _, chunk := range chunks {
		chunk = strings.TrimPrefix(chunk, "\n")
		if strings.TrimSpace(chunk) == "" {
			continue
		}
		f := strings.Split(chunk, "\x00")
		if len(f) != 11 {
			return nil, fmt.Errorf("unexpected git log record with %d fields", len(f))
		}
		parents := []string{}
		if strings.TrimSpace(f[8]) != "" {
			parents = strings.Fields(f[8])
		}
		res = append(res, CommitSummary{
			SHA: f[0], ShortSHA: f[1], AuthorName: f[2], AuthorEmail: f[3], AuthorDate: f[4],
			CommitterName: f[5], CommitterEmail: f[6], CommitterDate: f[7], Parents: parents,
			Subject: f[9], Body: strings.TrimSpace(f[10]),
		})
	}
	return res, nil
}

// ListCommits returns commit summaries for ref (optionally filtered by path),
// with offset/limit pagination. more reports whether additional commits exist.
func ListCommits(ctx context.Context, r *gitx.Runner, dir, ref, p string, limit, offset int) (commits []CommitSummary, more bool, err error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > MaxCommitsLimit {
		limit = MaxCommitsLimit
	}
	if offset < 0 {
		return nil, false, fmt.Errorf("offset must be >= 0")
	}
	cleanPath, err := CleanRepoPath(p)
	if err != nil {
		return nil, false, err
	}
	commit, err := ResolveCommit(ctx, r, dir, ref)
	if err != nil {
		return nil, false, err
	}
	args := []string{"log", "--no-color", commitFormat, fmt.Sprintf("--skip=%d", offset), fmt.Sprintf("-n%d", limit+1), commit}
	if cleanPath != "" {
		args = append(args, "--", cleanPath)
	}
	out, _, err := r.Run(ctx, dir, args...)
	if err != nil {
		return nil, false, err
	}
	all, err := parseCommitRecords(string(out))
	if err != nil {
		return nil, false, err
	}
	if len(all) > limit {
		return all[:limit], true, nil
	}
	return all, false, nil
}

// CommitDetail returns full commit metadata and message body.
func CommitDetail(ctx context.Context, r *gitx.Runner, dir, sha string) (CommitSummary, error) {
	if !hexOnlyRe.MatchString(sha) {
		return CommitSummary{}, fmt.Errorf("%w: commit %q", ErrNotFound, sha)
	}
	out, _, err := r.Run(ctx, dir, "log", "-1", "--no-color", commitFormat, sha)
	if err != nil {
		if ge, ok := err.(*gitx.Error); ok && ge.Code == 128 {
			return CommitSummary{}, fmt.Errorf("%w: commit %q", ErrNotFound, sha)
		}
		return CommitSummary{}, err
	}
	all, err := parseCommitRecords(string(out))
	if err != nil {
		return CommitSummary{}, err
	}
	if len(all) == 0 {
		return CommitSummary{}, fmt.Errorf("%w: commit %q", ErrNotFound, sha)
	}
	return all[0], nil
}

// DiffFile is one file's change summary.
type DiffFile struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary,omitempty"`
}

// DiffResult is a bounded unified diff plus file stats.
type DiffResult struct {
	SHA       string     `json:"sha"`
	Files     []DiffFile `json:"files"`
	Patch     string     `json:"patch"`
	Truncated bool       `json:"truncated"`
}

type limitWriter struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (l *limitWriter) Write(p []byte) (int, error) {
	remain := l.max - l.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			l.buf.Write(p[:remain])
			l.truncated = true
		} else {
			l.buf.Write(p)
		}
	} else if len(p) > 0 {
		l.truncated = true
	}
	return len(p), nil
}

// GetCommitDiff returns unified patch (bounded) and numstat for a commit.
func GetCommitDiff(ctx context.Context, r *gitx.Runner, dir, sha string) (DiffResult, error) {
	if !hexOnlyRe.MatchString(sha) {
		return DiffResult{}, fmt.Errorf("%w: commit %q", ErrNotFound, sha)
	}
	if _, _, err := r.Run(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err != nil {
		return DiffResult{}, fmt.Errorf("%w: commit %q", ErrNotFound, sha)
	}
	res := DiffResult{SHA: sha, Files: []DiffFile{}}
	numstatArgs := []string{"diff-tree", "--root", "--no-commit-id", "-r", "--numstat", "--no-color", "-M", sha}
	patchArgs := []string{"diff-tree", "--root", "--no-commit-id", "-r", "-p", "--no-color", "--no-ext-diff", "--no-textconv", "-M", sha}
	// For merge commits, diff against the first parent so the commit detail page
	// shows the changes the merge introduced instead of an empty patch.
	if parentsOut, _, perr := r.Run(ctx, dir, "rev-list", "--parents", "-n", "1", sha); perr == nil {
		if fields := strings.Fields(string(parentsOut)); len(fields) > 2 {
			firstParent := fields[1]
			numstatArgs = []string{"diff-tree", "--no-commit-id", "-r", "--numstat", "--no-color", "-M", firstParent, fields[0]}
			patchArgs = []string{"diff-tree", "--no-commit-id", "-r", "-p", "--no-color", "--no-ext-diff", "--no-textconv", "-M", firstParent, fields[0]}
		}
	}
	numstat, _, err := r.Run(ctx, dir, numstatArgs...)
	if err != nil {
		return DiffResult{}, err
	}
	for _, line := range strings.Split(string(numstat), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		df := DiffFile{Path: parts[2]}
		if parts[0] == "-" || parts[1] == "-" {
			df.Binary = true
		} else {
			df.Additions, _ = strconv.Atoi(parts[0])
			df.Deletions, _ = strconv.Atoi(parts[1])
		}
		res.Files = append(res.Files, df)
	}
	cmd := r.Command(ctx, dir, nil, patchArgs...)
	lw := &limitWriter{max: DiffLimit}
	var errBuf bytes.Buffer
	cmd.Stdout = lw
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return DiffResult{}, &gitx.Error{Args: []string{"diff-tree", sha}, Dir: dir, Stderr: errBuf.String(), Err: err}
	}
	res.Patch = lw.buf.String()
	res.Truncated = lw.truncated
	return res, nil
}

// WriteArchive streams git archive output for ref in "tar.gz" or "zip" format.
func WriteArchive(ctx context.Context, r *gitx.Runner, dir, ref, archiveFormat string, w io.Writer) error {
	commit, err := ResolveCommit(ctx, r, dir, ref)
	if err != nil {
		return err
	}
	var errBuf bytes.Buffer
	switch archiveFormat {
	case "zip":
		cmd := r.Command(ctx, dir, nil, "archive", "--format=zip", commit)
		cmd.Stdout = w
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			return &gitx.Error{Args: []string{"archive", commit}, Dir: dir, Stderr: errBuf.String(), Err: err}
		}
		return nil
	case "tar.gz":
		cmd := r.Command(ctx, dir, nil, "archive", "--format=tar", commit)
		cmd.Stderr = &errBuf
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		gz := gzip.NewWriter(w)
		if err := cmd.Start(); err != nil {
			return err
		}
		_, copyErr := io.Copy(gz, stdout)
		closeErr := gz.Close()
		waitErr := cmd.Wait()
		if waitErr != nil {
			return &gitx.Error{Args: []string{"archive", commit}, Dir: dir, Stderr: errBuf.String(), Err: waitErr}
		}
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	default:
		return fmt.Errorf("unsupported archive format %q", archiveFormat)
	}
}
