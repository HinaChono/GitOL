package gitx

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1" //nolint:gosec // SHA-1 is required for Git sha1 repositories
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/HinaChono/GitOL/internal/core/format"
)

// ObjectInfo describes one Git object in a local repository.
type ObjectInfo struct {
	OID  string
	Type string
	Size int64
}

// ListAllObjects lists every object stored in the local repository (loose or packed).
func ListAllObjects(ctx context.Context, r *Runner, dir string) ([]ObjectInfo, error) {
	out, _, err := r.Run(ctx, dir, "cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objecttype) %(objectsize)")
	if err != nil {
		return nil, err
	}
	var res []ObjectInfo
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, fmt.Errorf("unexpected cat-file batch-check line %q", line)
		}
		size, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid object size in %q: %w", line, err)
		}
		res = append(res, ObjectInfo{OID: f[0], Type: f[1], Size: size})
	}
	return res, nil
}

// CatFileBatch reads several Git objects using one `git cat-file --batch` process.
// Callback invocations happen sequentially in request order.
func CatFileBatch(ctx context.Context, r *Runner, dir string, oids []string, fn func(oid, typ string, data []byte) error) error {
	if len(oids) == 0 {
		return nil
	}
	cmd := r.Command(ctx, dir, nil, "cat-file", "--batch")
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		bw := bufio.NewWriter(stdin)
		for _, oid := range oids {
			_, _ = bw.WriteString(oid)
			_ = bw.WriteByte('\n')
		}
		_ = bw.Flush()
		_ = stdin.Close()
	}()
	br := bufio.NewReaderSize(stdout, 64*1024)
	var cbErr error
	for _, want := range oids {
		header, herr := br.ReadString('\n')
		if herr != nil {
			cbErr = fmt.Errorf("cat-file header for %s: %w", want, herr)
			break
		}
		header = strings.TrimRight(header, "\r\n")
		fields := strings.Fields(header)
		if len(fields) == 2 && fields[1] == "missing" {
			cbErr = fmt.Errorf("object %s is missing", want)
			break
		}
		if len(fields) != 3 {
			cbErr = fmt.Errorf("unexpected cat-file header %q", header)
			break
		}
		oid, typ := fields[0], fields[1]
		size, perr := strconv.ParseInt(fields[2], 10, 64)
		if perr != nil || size < 0 {
			cbErr = fmt.Errorf("invalid cat-file size in %q", header)
			break
		}
		data := make([]byte, size)
		if _, rerr := io.ReadFull(br, data); rerr != nil {
			cbErr = fmt.Errorf("read object %s: %w", oid, rerr)
			break
		}
		// Trailing newline after object data.
		if _, nerr := br.ReadByte(); nerr != nil {
			cbErr = fmt.Errorf("read object %s trailer: %w", oid, nerr)
			break
		}
		if cbErr = fn(oid, typ, data); cbErr != nil {
			break
		}
	}
	_ = stdout.Close()
	waitErr := cmd.Wait()
	if cbErr != nil {
		return cbErr
	}
	if waitErr != nil {
		return &Error{Args: []string{"cat-file", "--batch"}, Dir: dir, Stderr: errBuf.String(), Err: waitErr}
	}
	return nil
}

// ReadObject returns the type and raw content of one Git object.
func ReadObject(ctx context.Context, r *Runner, dir, oid string) (typ string, data []byte, err error) {
	err = CatFileBatch(ctx, r, dir, []string{oid}, func(_, t string, d []byte) error {
		typ = t
		data = append([]byte(nil), d...)
		return nil
	})
	return typ, data, err
}

// StreamObject streams the content of a Git object of the given type to w.
func StreamObject(ctx context.Context, r *Runner, dir, typ, oid string, w io.Writer) error {
	cmd := r.Command(ctx, dir, nil, "cat-file", typ, oid)
	var errBuf bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return &Error{Args: []string{"cat-file", typ, oid}, Dir: dir, Stderr: errBuf.String(), Err: err}
	}
	return nil
}

// ResolveCommitTree resolves ref to a commit OID and its root tree OID.
func ResolveCommitTree(ctx context.Context, r *Runner, dir, ref string) (commitOID, treeOID string, err error) {
	out, stderr, err := r.Run(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", "", &Error{Args: []string{"rev-parse", ref + "^{commit}"}, Dir: dir, Stderr: string(stderr), Err: err}
	}
	commitOID = strings.TrimSpace(string(out))
	out, stderr, err = r.Run(ctx, dir, "rev-parse", "--verify", "--quiet", commitOID+"^{tree}")
	if err != nil {
		return "", "", &Error{Args: []string{"rev-parse", commitOID + "^{tree}"}, Dir: dir, Stderr: string(stderr), Err: err}
	}
	return commitOID, strings.TrimSpace(string(out)), nil
}

// TreeIndexForCommit builds a recursive flat tree index for commitOID.
func TreeIndexForCommit(ctx context.Context, r *Runner, dir, commitOID, objectFormat string) (*format.TreeIndex, error) {
	if err := format.ValidateOIDForFormat(commitOID, objectFormat); err != nil {
		return nil, err
	}
	rootOut, _, err := r.Run(ctx, dir, "rev-parse", "--verify", commitOID+"^{tree}")
	if err != nil {
		return nil, err
	}
	rootTree := strings.TrimSpace(string(rootOut))
	out, _, err := r.Run(ctx, dir, "ls-tree", "-r", "-z", "-l", commitOID)
	if err != nil {
		return nil, err
	}
	idx := &format.TreeIndex{Schema: format.SchemaTree, FormatVersion: format.FormatVersion, Tree: rootTree, Entries: []format.TreeIndexEntry{}}
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("unexpected ls-tree record %q", rec)
		}
		meta := strings.Fields(string(rec[:tab]))
		pathStr := string(rec[tab+1:])
		if len(meta) != 4 {
			return nil, fmt.Errorf("unexpected ls-tree meta %q", rec[:tab])
		}
		size := int64(0)
		if meta[3] != "-" {
			size, err = strconv.ParseInt(meta[3], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid ls-tree size %q: %w", meta[3], err)
			}
		}
		if meta[1] != "blob" && meta[1] != "commit" {
			continue
		}
		if err := format.ValidateOIDForFormat(meta[2], objectFormat); err != nil {
			return nil, fmt.Errorf("ls-tree oid %q: %w", meta[2], err)
		}
		idx.Entries = append(idx.Entries, format.TreeIndexEntry{Path: pathStr, Mode: meta[0], Type: meta[1], OID: meta[2], Size: size})
	}
	return idx, nil
}

func objectHash(objectFormat string, parts ...[]byte) (string, error) {
	switch objectFormat {
	case format.ObjectFormatSHA1:
		h := sha1.New() //nolint:gosec // required for Git sha1 object IDs
		for _, p := range parts {
			_, _ = h.Write(p)
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	case format.ObjectFormatSHA256:
		h := sha256.New()
		for _, p := range parts {
			_, _ = h.Write(p)
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	default:
		return "", fmt.Errorf("unsupported object format %q", objectFormat)
	}
}

// HashObject computes the Git object ID for typ/content without writing anything.
func HashObject(typ string, data []byte, objectFormat string) (string, error) {
	header := []byte(fmt.Sprintf("%s %d\x00", typ, len(data)))
	return objectHash(objectFormat, header, data)
}

// MakeLooseObject encodes typ/content as a zlib-compressed loose Git object and
// returns the deterministic object ID together with the loose bytes.
func MakeLooseObject(typ string, data []byte, objectFormat string) (oid string, loose []byte, err error) {
	header := []byte(fmt.Sprintf("%s %d\x00", typ, len(data)))
	oid, err = objectHash(objectFormat, header, data)
	if err != nil {
		return "", nil, err
	}
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	if err != nil {
		return "", nil, err
	}
	if _, err := zw.Write(header); err != nil {
		return "", nil, err
	}
	if _, err := zw.Write(data); err != nil {
		return "", nil, err
	}
	if err := zw.Close(); err != nil {
		return "", nil, err
	}
	return oid, buf.Bytes(), nil
}

// VerifyLooseObject decodes a loose Git object, recomputes and returns its ID.
func VerifyLooseObject(loose []byte, objectFormat string) (typ, oid string, content []byte, err error) {
	zr, err := zlib.NewReader(bytes.NewReader(loose))
	if err != nil {
		return "", "", nil, err
	}
	raw, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil {
		return "", "", nil, err
	}
	nul := bytes.IndexByte(raw, 0)
	if nul < 0 {
		return "", "", nil, fmt.Errorf("loose object header missing")
	}
	header := string(raw[:nul])
	body := raw[nul+1:]
	fields := strings.Fields(header)
	if len(fields) != 2 {
		return "", "", nil, fmt.Errorf("invalid loose object header %q", header)
	}
	typ = fields[0]
	switch typ {
	case "blob", "tree", "commit", "tag":
	default:
		return "", "", nil, fmt.Errorf("unsupported loose object type %q", typ)
	}
	size, perr := strconv.ParseInt(fields[1], 10, 32)
	if perr != nil || int64(len(body)) != size {
		return "", "", nil, fmt.Errorf("loose object size mismatch: header %d body %d", size, len(body))
	}
	oid, err = HashObject(typ, body, objectFormat)
	if err != nil {
		return "", "", nil, err
	}
	return typ, oid, body, nil
}

func loosePath(gitDir, oid string) string {
	if len(oid) < 3 {
		return filepath.Join(gitDir, "objects", oid)
	}
	return filepath.Join(gitDir, "objects", oid[:2], oid[2:])
}

// WriteLooseObject writes encoded loose object bytes into a Git directory.
// Existing objects are left untouched.
func WriteLooseObject(gitDir, oid string, loose []byte) error {
	dest := loosePath(gitDir, oid)
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(loose); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o444); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, dest)
}

// WriteLooseObjectFromContent encodes and writes a Git object from raw content.
func WriteLooseObjectFromContent(gitDir, typ string, data []byte, objectFormat string) (string, error) {
	oid, loose, err := MakeLooseObject(typ, data, objectFormat)
	if err != nil {
		return "", err
	}
	return oid, WriteLooseObject(gitDir, oid, loose)
}

// WriteLooseBlobFromReader reconstructs a loose blob object directly from raw
// blob bytes streamed from cloud storage, verifying size and OID while writing.
func WriteLooseBlobFromReader(ctx context.Context, gitDir, expectedOID string, size int64, raw io.Reader, objectFormat string) error {
	if size < 0 {
		return fmt.Errorf("unknown blob size for %s", expectedOID)
	}
	dest := loosePath(gitDir, expectedOID)
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".blob-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	zw, err := zlib.NewWriterLevel(tmp, zlib.BestSpeed)
	if err != nil {
		tmp.Close()
		return err
	}
	header := []byte(fmt.Sprintf("blob %d\x00", size))
	if _, err := zw.Write(header); err != nil {
		zw.Close()
		tmp.Close()
		return err
	}
	hash := newObjectHasher(objectFormat)
	_, _ = hash.Write(header)
	written, copyErr := copyWithContext(ctx, io.MultiWriter(zw, hash), raw)
	if copyErr != nil {
		zw.Close()
		tmp.Close()
		return copyErr
	}
	if written != size {
		zw.Close()
		tmp.Close()
		return fmt.Errorf("blob %s size mismatch: expected %d got %d", expectedOID, size, written)
	}
	if err := zw.Close(); err != nil {
		tmp.Close()
		return err
	}
	if got := hash.Hex(); got != expectedOID {
		tmp.Close()
		return fmt.Errorf("blob %s content mismatch: computed %s", expectedOID, got)
	}
	if err := tmp.Chmod(0o444); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, dest)
}

type objectHasher struct {
	format string
	hash   io.Writer
	sum    func() []byte
}

func newObjectHasher(objectFormat string) *objectHasher {
	switch objectFormat {
	case format.ObjectFormatSHA256:
		h := sha256.New()
		return &objectHasher{format: objectFormat, hash: h, sum: func() []byte { return h.Sum(nil) }}
	default:
		h := sha1.New() //nolint:gosec // required for Git sha1 object IDs
		return &objectHasher{format: objectFormat, hash: h, sum: func() []byte { return h.Sum(nil) }}
	}
}

func (h *objectHasher) Write(p []byte) (int, error) { return h.hash.Write(p) }
func (h *objectHasher) Hex() string                 { return hex.EncodeToString(h.sum()) }

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return total, werr
			}
			total += int64(n)
		}
		if rerr != nil {
			if rerr == io.EOF {
				return total, nil
			}
			return total, rerr
		}
	}
}

// SnapshotObjects is the flat object inventory for a set of refs.
type SnapshotObjects struct {
	RefCommits  map[string]string
	CommitTrees map[string]string
	Objects     []format.ObjectRef
	Blobs       []format.BlobRef
}

// BuildSnapshotObjects walks every object reachable from refs and returns the
// complete flat inventory needed by a cloud snapshot.
func BuildSnapshotObjects(ctx context.Context, r *Runner, dir string, refs map[string]string, objectFormat string) (*SnapshotObjects, error) {
	if err := ValidateRefs(refs); err != nil {
		return nil, err
	}
	out := &SnapshotObjects{RefCommits: map[string]string{}, CommitTrees: map[string]string{}}
	if len(refs) == 0 {
		return out, nil
	}
	refCommits := map[string]string{}
	var input strings.Builder
	for _, ref := range format.SortedPaths(refs) {
		oid := refs[ref]
		input.WriteString(oid)
		input.WriteByte('\n')
		peeled, _, err := r.Run(ctx, dir, "rev-parse", "--verify", "--quiet", oid+"^{commit}")
		if err != nil {
			return nil, fmt.Errorf("ref %s (%s) does not peel to a commit: %w", ref, oid, err)
		}
		c := strings.TrimSpace(string(peeled))
		if err := format.ValidateOIDForFormat(c, objectFormat); err != nil {
			return nil, fmt.Errorf("ref %s commit: %w", ref, err)
		}
		out.RefCommits[ref] = c
		refCommits[ref] = c
	}
	outList, _, err := r.RunInputCapture(ctx, dir, strings.NewReader(input.String()), "rev-list", "--objects", "--no-object-names", "--stdin")
	if err != nil {
		return nil, err
	}
	all := map[string]bool{}
	for _, line := range strings.Split(string(outList), "\n") {
		oid := strings.TrimSpace(line)
		if oid != "" {
			all[oid] = true
		}
	}
	// Annotated tag objects are ref tips but are not always emitted by rev-list.
	for _, oid := range refs {
		all[oid] = true
	}
	// Include tag objects reachable through tag-of-tag chains.
	queue := make([]string, 0, len(refs))
	for _, oid := range refs {
		queue = append(queue, oid)
	}
	for len(queue) > 0 {
		oid := queue[0]
		queue = queue[1:]
		typ, data, err := ReadObject(ctx, r, dir, oid)
		if err != nil {
			return nil, err
		}
		if typ == "tag" {
			target := tagObjectTarget(data)
			if target != "" && format.ValidateOIDForFormat(target, objectFormat) == nil && !all[target] {
				// Tag targets that are tags must be uploaded as objects; commits/trees/blobs
				// are already reached by rev-list.
				if tt, _, terr := ReadObject(ctx, r, dir, target); terr == nil && tt == "tag" {
					all[target] = true
				}
				queue = append(queue, target)
			}
		}
	}
	oids := make([]string, 0, len(all))
	for oid := range all {
		oids = append(oids, oid)
	}
	// Verify object format and fetch type/size in one batch-check invocation.
	cmd := r.Command(ctx, dir, nil, "cat-file", "--batch-check=%(objectname) %(objecttype) %(objectsize)")
	cmd.Stdin = strings.NewReader(strings.Join(oids, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, &Error{Args: []string{"cat-file", "--batch-check"}, Dir: dir, Stderr: stderr.String(), Err: err}
	}
	objectSeen := map[string]bool{}
	blobSeen := map[string]bool{}
	commitOIDs := []string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "missing" {
			return nil, fmt.Errorf("reachable object %s is missing", f[0])
		}
		if len(f) != 3 {
			return nil, fmt.Errorf("unexpected cat-file batch-check line %q", line)
		}
		oid, typ := f[0], f[1]
		if err := format.ValidateOIDForFormat(oid, objectFormat); err != nil {
			return nil, err
		}
		size, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil || size < 0 {
			return nil, fmt.Errorf("invalid object size in %q", line)
		}
		switch typ {
		case "blob":
			if !blobSeen[oid] {
				blobSeen[oid] = true
				out.Blobs = append(out.Blobs, format.BlobRef{OID: oid, Size: size})
			}
		case "commit":
			if !objectSeen[oid] {
				objectSeen[oid] = true
				out.Objects = append(out.Objects, format.ObjectRef{OID: oid, Type: typ, Size: size})
				commitOIDs = append(commitOIDs, oid)
			}
		case "tree", "tag":
			if !objectSeen[oid] {
				objectSeen[oid] = true
				out.Objects = append(out.Objects, format.ObjectRef{OID: oid, Type: typ, Size: size})
			}
		default:
			return nil, fmt.Errorf("unsupported object type %q for %s", typ, oid)
		}
	}
	sort.Slice(out.Objects, func(i, j int) bool { return out.Objects[i].OID < out.Objects[j].OID })
	sort.Slice(out.Blobs, func(i, j int) bool { return out.Blobs[i].OID < out.Blobs[j].OID })
	if len(commitOIDs) > 0 {
		if err := CatFileBatch(ctx, r, dir, commitOIDs, func(oid, typ string, data []byte) error {
			if typ != "commit" {
				return fmt.Errorf("object %s expected commit, got %s", oid, typ)
			}
			tree := commitObjectTree(data)
			if err := format.ValidateOIDForFormat(tree, objectFormat); err != nil {
				return fmt.Errorf("commit %s tree: %w", oid, err)
			}
			out.CommitTrees[oid] = tree
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func commitObjectTree(data []byte) string {
	line := data
	if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
		line = data[:idx]
	}
	if bytes.HasPrefix(line, []byte("tree ")) {
		return strings.TrimSpace(string(line[5:]))
	}
	return ""
}

func tagObjectTarget(data []byte) string {
	line := data
	if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
		line = data[:idx]
	}
	if bytes.HasPrefix(line, []byte("object ")) {
		return strings.TrimSpace(string(line[7:]))
	}
	return ""
}

// ReadLooseFile reads the on-disk loose object bytes for oid from a Git dir.
// Returns os.ErrNotExist when the object is not loose.
func ReadLooseFile(gitDir, oid string) ([]byte, error) {
	return os.ReadFile(loosePath(gitDir, oid))
}

// TreeIndexForTree builds a recursive flat tree index for a root tree OID.
func TreeIndexForTree(ctx context.Context, r *Runner, dir, treeOID, objectFormat string) (*format.TreeIndex, error) {
	if err := format.ValidateOIDForFormat(treeOID, objectFormat); err != nil {
		return nil, err
	}
	out, _, err := r.Run(ctx, dir, "ls-tree", "-r", "-z", "-l", treeOID)
	if err != nil {
		return nil, err
	}
	idx := &format.TreeIndex{Schema: format.SchemaTree, FormatVersion: format.FormatVersion, Tree: treeOID, Entries: []format.TreeIndexEntry{}}
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("unexpected ls-tree record %q", rec)
		}
		meta := strings.Fields(string(rec[:tab]))
		pathStr := string(rec[tab+1:])
		if len(meta) != 4 {
			return nil, fmt.Errorf("unexpected ls-tree meta %q", rec[:tab])
		}
		size := int64(0)
		if meta[3] != "-" {
			size, err = strconv.ParseInt(meta[3], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid ls-tree size %q: %w", meta[3], err)
			}
		}
		if meta[1] != "blob" && meta[1] != "commit" {
			continue
		}
		if err := format.ValidateOIDForFormat(meta[2], objectFormat); err != nil {
			return nil, fmt.Errorf("ls-tree oid %q: %w", meta[2], err)
		}
		idx.Entries = append(idx.Entries, format.TreeIndexEntry{Path: pathStr, Mode: meta[0], Type: meta[1], OID: meta[2], Size: size})
	}
	return idx, nil
}
