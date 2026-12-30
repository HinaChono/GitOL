package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/repo"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/txn"
)

// cloudView gives read-only access to a flat cloud copy without downloading a
// whole repository or materializing a local mirror. Tree listings fetch only the snapshot
// and one tree JSON; opening a file fetches only that blob.
type cloudView struct {
	backend storage.Backend
	name    string
	state   *format.State
	snap    *format.Snapshot
}

func openCloudView(ctx context.Context, sm *StorageManager, storageID, name string) (*cloudView, error) {
	b, err := sm.Backend(storageID)
	if err != nil {
		return nil, err
	}
	st, _, err := txn.ReadState(ctx, b, name)
	if err != nil {
		return nil, err
	}
	cv := &cloudView{backend: b, name: name, state: st}
	if st.Snapshot != nil {
		snap, err := txn.LoadSnapshot(ctx, b, name, *st.Snapshot)
		if err != nil {
			return nil, err
		}
		if err := format.ValidateSnapshotObjectFormat(snap, st.ObjectFormat); err != nil {
			return nil, err
		}
		cv.snap = snap
	}
	return cv, nil
}

func (cv *cloudView) resolveCommit(ctx context.Context, refQ string) (string, error) {
	if refQ == "" {
		refQ = cv.state.DefaultBranch
	}
	if cv.snap == nil {
		return "", fmt.Errorf("%w: empty repository", repo.ErrNotFound)
	}
	ref := refQ
	if !strings.HasPrefix(ref, "refs/") && !isHexString(ref) {
		if _, ok := cv.snap.Refs["refs/heads/"+ref]; ok {
			ref = "refs/heads/" + ref
		} else if _, ok := cv.snap.Refs["refs/tags/"+ref]; ok {
			ref = "refs/tags/" + ref
		}
	}
	if oid, ok := cv.snap.Refs[ref]; ok {
		if c := cv.snap.RefCommits[ref]; c != "" {
			return c, nil
		}
		// Must be a commit OID (or peel via object type below).
		if _, ok := cv.snap.CommitTrees[oid]; ok {
			return oid, nil
		}
		c, err := cv.peelToCommit(ctx, oid)
		if err != nil {
			return "", err
		}
		return c, nil
	}
	if isHexString(ref) {
		if _, ok := cv.snap.CommitTrees[ref]; ok {
			return ref, nil
		}
		if len(ref) >= 4 && len(ref) < 64 {
			var match string
			for commit := range cv.snap.CommitTrees {
				if strings.HasPrefix(commit, ref) {
					if match != "" {
						return "", fmt.Errorf("%w: ambiguous commit %q", repo.ErrNotFound, refQ)
					}
					match = commit
				}
			}
			if match != "" {
				return match, nil
			}
		}
	}
	return "", fmt.Errorf("%w: ref %q", repo.ErrNotFound, refQ)
}

func isHexString(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (cv *cloudView) readObject(ctx context.Context, oid string) (typ string, data []byte, err error) {
	key := format.ObjectKey(cv.name, oid)
	rc, _, err := cv.backend.Get(ctx, key)
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, 128<<20+1))
	if err != nil {
		return "", nil, err
	}
	if len(raw) > 128<<20 {
		return "", nil, fmt.Errorf("object %s too large", oid)
	}
	typ, got, content, err := gitx.VerifyLooseObject(raw, cv.state.ObjectFormat)
	if err != nil {
		return "", nil, err
	}
	if got != oid {
		return "", nil, fmt.Errorf("object %s hash mismatch %s", oid, got)
	}
	return typ, content, nil
}

func (cv *cloudView) peelToCommit(ctx context.Context, oid string) (string, error) {
	cur := oid
	for i := 0; i < 8; i++ {
		typ, data, err := cv.readObject(ctx, cur)
		if err != nil {
			return "", err
		}
		switch typ {
		case "commit":
			return cur, nil
		case "tag":
			line := string(data)
			if idx := strings.IndexByte(line, '\n'); idx >= 0 {
				line = line[:idx]
			}
			if strings.HasPrefix(line, "object ") {
				cur = strings.TrimSpace(strings.TrimPrefix(line, "object "))
				continue
			}
		}
		return "", fmt.Errorf("%w: object %s does not peel to a commit", repo.ErrNotFound, oid)
	}
	return "", fmt.Errorf("%w: tag chain too deep", repo.ErrNotFound)
}

func (cv *cloudView) treeIndex(ctx context.Context, commit string) (*format.TreeIndex, error) {
	tree, ok := cv.snap.CommitTrees[commit]
	if !ok {
		return nil, fmt.Errorf("%w: commit %q", repo.ErrNotFound, commit)
	}
	rc, _, err := cv.backend.Get(ctx, format.TreeKey(cv.name, tree))
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 64<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 64<<20 {
		return nil, fmt.Errorf("tree index too large")
	}
	var idx format.TreeIndex
	if err := format.Unmarshal(data, &idx); err != nil {
		return nil, err
	}
	if err := format.ValidateTreeIndex(&idx); err != nil {
		return nil, err
	}
	if idx.Tree != tree {
		return nil, fmt.Errorf("tree index mismatch")
	}
	return &idx, nil
}

func sortTreeEntries(entries []repo.TreeEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		di := entries[i].Type == "dir"
		dj := entries[j].Type == "dir"
		if di != dj {
			return di
		}
		li, lj := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if li != lj {
			return li < lj
		}
		return entries[i].Name < entries[j].Name
	})
}

func (cv *cloudView) listTree(ctx context.Context, refQ, pathQ string) (string, []repo.TreeEntry, string, error) {
	clean, err := repo.CleanRepoPath(pathQ)
	if err != nil {
		return "", nil, "", err
	}
	commit, err := cv.resolveCommit(ctx, refQ)
	if err != nil {
		return "", nil, "", err
	}
	idx, err := cv.treeIndex(ctx, commit)
	if err != nil {
		return "", nil, "", err
	}
	if clean != "" {
		// Must be a directory prefix: either descendants exist or exact entry is a file.
		for _, e := range idx.Entries {
			if e.Path == clean {
				if e.Type == "blob" || e.Type == "commit" {
					return commit, nil, "", repo.ErrNotDirectory
				}
			}
		}
		hasDesc := false
		prefix := clean + "/"
		for _, e := range idx.Entries {
			if strings.HasPrefix(e.Path, prefix) {
				hasDesc = true
				break
			}
		}
		if !hasDesc {
			return commit, nil, "", fmt.Errorf("%w: path %q", repo.ErrNotFound, clean)
		}
	}
	prefix := ""
	if clean != "" {
		prefix = clean + "/"
	}
	dirs := map[string]bool{}
	entries := []repo.TreeEntry{}
	for _, e := range idx.Entries {
		if prefix != "" && !strings.HasPrefix(e.Path, prefix) {
			continue
		}
		rest := strings.TrimPrefix(e.Path, prefix)
		if rest == "" {
			continue
		}
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			dname := rest[:slash]
			if !dirs[dname] {
				dirs[dname] = true
				entries = append(entries, repo.TreeEntry{
					Name: dname, Path: path.Join(clean, dname), Type: "dir", Mode: "040000", OID: "", Size: 0,
				})
			}
			continue
		}
		typ := "file"
		if e.Type == "commit" {
			typ = "commit"
		}
		entries = append(entries, repo.TreeEntry{
			Name: rest, Path: e.Path, Type: typ, Mode: e.Mode, OID: e.OID, Size: e.Size,
		})
	}
	sortTreeEntries(entries)
	return commit, entries, clean, nil
}

func parseCloudCommit(oid string, data []byte) repo.CommitSummary {
	cs := repo.CommitSummary{SHA: oid, ShortSHA: oid, Parents: []string{}}
	if len(oid) > 7 {
		cs.ShortSHA = oid[:7]
	}
	header, msg := string(data), ""
	if idx := bytes.Index(data, []byte("\n\n")); idx >= 0 {
		header = string(data[:idx])
		msg = string(data[idx+2:])
	}
	for _, line := range strings.Split(header, "\n") {
		switch {
		case strings.HasPrefix(line, "parent "):
			cs.Parents = append(cs.Parents, strings.TrimSpace(strings.TrimPrefix(line, "parent ")))
		case strings.HasPrefix(line, "author "):
			cs.AuthorName, cs.AuthorEmail, cs.AuthorDate = parseIdentity(strings.TrimPrefix(line, "author "))
		case strings.HasPrefix(line, "committer "):
			cs.CommitterName, cs.CommitterEmail, cs.CommitterDate = parseIdentity(strings.TrimPrefix(line, "committer "))
		}
	}
	msg = strings.TrimSpace(msg)
	if idx := strings.IndexByte(msg, '\n'); idx >= 0 {
		cs.Subject = msg[:idx]
		cs.Body = strings.TrimSpace(msg[idx+1:])
	} else {
		cs.Subject = msg
	}
	return cs
}

func parseIdentity(s string) (name, email, date string) {
	open := strings.LastIndex(s, " <")
	closeIdx := strings.LastIndex(s, "> ")
	if open < 0 || closeIdx < open {
		return strings.TrimSpace(s), "", ""
	}
	name = strings.TrimSpace(s[:open])
	email = s[open+2 : closeIdx]
	rest := strings.Fields(strings.TrimSpace(s[closeIdx+2:]))
	if len(rest) > 0 {
		if sec, err := strconv.ParseInt(rest[0], 10, 64); err == nil {
			date = time.Unix(sec, 0).UTC().Format(time.RFC3339)
		}
	}
	return name, email, date
}

func (cv *cloudView) blobEntry(ctx context.Context, refQ, pathQ string) (repo.TreeEntry, string, error) {
	clean, err := repo.CleanRepoPath(pathQ)
	if err != nil || clean == "" {
		return repo.TreeEntry{}, "", fmt.Errorf("%w: path %q", repo.ErrNotFound, pathQ)
	}
	commit, err := cv.resolveCommit(ctx, refQ)
	if err != nil {
		return repo.TreeEntry{}, "", err
	}
	idx, err := cv.treeIndex(ctx, commit)
	if err != nil {
		return repo.TreeEntry{}, "", err
	}
	for _, e := range idx.Entries {
		if e.Path == clean {
			// A directory exists if any entry has this prefix.
			for _, other := range idx.Entries {
				if strings.HasPrefix(other.Path, clean+"/") {
					return repo.TreeEntry{}, "", repo.ErrNotFile
				}
			}
			if e.Type != "blob" {
				return repo.TreeEntry{}, "", repo.ErrNotFile
			}
			return repo.TreeEntry{Name: path.Base(clean), Path: clean, Type: "file", Mode: e.Mode, OID: e.OID, Size: e.Size}, commit, nil
		}
	}
	// Might be a directory path with descendants.
	for _, e := range idx.Entries {
		if strings.HasPrefix(e.Path, clean+"/") {
			return repo.TreeEntry{}, "", repo.ErrNotFile
		}
	}
	return repo.TreeEntry{}, "", fmt.Errorf("%w: path %q", repo.ErrNotFound, clean)
}

func (cv *cloudView) readBlobPreview(ctx context.Context, e repo.TreeEntry, limit int) (repo.BlobResult, error) {
	res := repo.BlobResult{Path: e.Path, Name: e.Name, OID: e.OID, Mode: e.Mode, Size: e.Size}
	if e.Size > int64(limit) {
		res.Truncated = true
		return res, nil
	}
	rc, _, err := cv.backend.Get(ctx, format.BlobKey(cv.name, e.OID))
	if err != nil {
		return repo.BlobResult{}, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return repo.BlobResult{}, err
	}
	if len(data) > limit {
		res.Truncated = true
		return res, nil
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		res.Binary = true
		return res, nil
	}
	res.Content = string(data)
	return res, nil
}

// cloudTreeResponse builds the tree API payload directly from a cloud copy.
func (a *App) cloudTreeResponse(ctx context.Context, meta *LocalRepoMeta, storageID, refQ, pathQ string) (*repoTreeResponse, error) {
	cv, err := openCloudView(ctx, a.sm, storageID, meta.Name)
	if err != nil {
		return nil, err
	}
	if refQ == "" {
		refQ = meta.DefaultBranch
	}
	if cv.state.Snapshot == nil {
		if (refQ == meta.DefaultBranch) && pathQ == "" && cv.state.RepoID == meta.RepoID {
			return &repoTreeResponse{Ref: refQ, Path: "", Empty: true, Entries: []repo.TreeEntry{}}, nil
		}
		if pathQ != "" {
			return nil, fmt.Errorf("%w: repository is empty", repo.ErrNotFound)
		}
	}
	commit, entries, clean, err := cv.listTree(ctx, refQ, pathQ)
	if err != nil {
		return nil, err
	}
	typ, data, err := cv.readObject(ctx, commit)
	if err != nil || typ != "commit" {
		return nil, fmt.Errorf("read commit %s: %w", commit, err)
	}
	detail := parseCloudCommit(commit, data)
	var readme *ReadmeRef
	for _, pref := range []string{"readme.md", "readme.markdown", "readme"} {
		for _, e := range entries {
			if e.Type == "file" && strings.EqualFold(e.Name, pref) {
				readme = &ReadmeRef{Name: e.Name, Path: e.Path, OID: e.OID}
				break
			}
		}
		if readme != nil {
			break
		}
	}
	return &repoTreeResponse{Ref: refQ, Path: clean, Empty: false, Commit: &detail, Entries: entries, Readme: readme}, nil
}

func (a *App) cloudBlobResponse(ctx context.Context, meta *LocalRepoMeta, storageID, refQ, pathQ string) (*blobResponse, error) {
	cv, err := openCloudView(ctx, a.sm, storageID, meta.Name)
	if err != nil {
		return nil, err
	}
	if refQ == "" {
		refQ = meta.DefaultBranch
	}
	e, _, err := cv.blobEntry(ctx, refQ, pathQ)
	if err != nil {
		return nil, err
	}
	preview, err := cv.readBlobPreview(ctx, e, repo.BlobPreviewLimit)
	if err != nil {
		return nil, err
	}
	repoPath := urlPathEscape(meta.Owner) + "/" + urlPathEscape(meta.Name)
	return &blobResponse{
		Path: preview.Path, Name: preview.Name, OID: preview.OID, Mode: preview.Mode, Size: preview.Size,
		Binary: preview.Binary, Truncated: preview.Truncated, Content: preview.Content,
		DownloadURL: rawURLFor(repoPath, refQ, preview.Path),
	}, nil
}

func urlPathEscape(s string) string {
	// owner/name slugs only contain URL-safe characters; keep helper explicit.
	return strings.ReplaceAll(s, "/", "%2F")
}

func (a *App) cloudBranchRefs(ctx context.Context, meta *LocalRepoMeta, storageID string) ([]repo.RefInfo, []repo.RefInfo, error) {
	cv, err := openCloudView(ctx, a.sm, storageID, meta.Name)
	if err != nil {
		return nil, nil, err
	}
	branches, tags := []repo.RefInfo{}, []repo.RefInfo{}
	if cv.snap == nil {
		return branches, tags, nil
	}
	for ref, oid := range cv.snap.Refs {
		commit := cv.snap.RefCommits[ref]
		if commit == "" {
			commit = oid
		}
		if strings.HasPrefix(ref, "refs/heads/") {
			name := strings.TrimPrefix(ref, "refs/heads/")
			branches = append(branches, repo.RefInfo{Name: name, Ref: ref, Commit: commit, IsDefault: name == meta.DefaultBranch})
		} else if strings.HasPrefix(ref, "refs/tags/") {
			name := strings.TrimPrefix(ref, "refs/tags/")
			info := repo.RefInfo{Name: name, Ref: ref, Commit: commit}
			// Annotated tags have ref oid different from peeled commit.
			if oid != commit && cv.snap.CommitTrees[commit] != "" {
				// Could be annotated tag; mark it (object type is in snapshot Objects).
				for _, o := range cv.snap.Objects {
					if o.OID == oid && o.Type == "tag" {
						info.Annotated = true
						info.TagOID = oid
						break
					}
				}
			}
			tags = append(tags, info)
		}
	}
	sort.Slice(branches, func(i, j int) bool { return branches[i].Name < branches[j].Name })
	sort.Slice(tags, func(i, j int) bool { return tags[i].Name < tags[j].Name })
	return branches, tags, nil
}

var _ = storage.ErrNotFound
var _ = errors.Is
