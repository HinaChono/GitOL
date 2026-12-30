package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/core/cache"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/storage"
)

const maxSnapshotBytes = 8 << 20
const maxObjectBytes = 128 << 20

// SyncOptions configures SyncMirror.
type SyncOptions struct {
	Runner    *gitx.Runner
	Layout    *cache.Layout
	Backend   storage.Backend
	StorageID string
	Name      string
	State     *format.State
	Force     bool
}

func repoPrefix(name string) string { return "repos/" + name + "/" }

func snapPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// SyncMirror materializes the disposable local bare mirror from a v2 cloud
// snapshot's flat object files. Only the snapshot's reachable objects are
// fetched; browsing does not use this path (it reads tree indexes and single
// blobs directly).
func SyncMirror(ctx context.Context, opts SyncOptions) error {
	if opts.Runner == nil || opts.Layout == nil || opts.Backend == nil || opts.State == nil {
		return errors.New("sync mirror: missing required option")
	}
	if err := format.ValidateState(opts.State); err != nil {
		return fmt.Errorf("sync mirror: invalid state: %w", err)
	}
	st := opts.State
	layout := opts.Layout
	r := opts.Runner
	if err := layout.EnsureDirs(); err != nil {
		return err
	}
	if err := gitx.EnsureHooks(layout.HooksDir); err != nil {
		return err
	}
	mirrorDir := layout.MirrorDir(opts.StorageID, opts.Name)
	metaPath := layout.MetaFile(opts.StorageID, opts.Name)

	if !opts.Force {
		if meta, ok := cache.ReadMirrorMeta(metaPath); ok &&
			meta.Generation == st.Generation && snapPtrEqual(meta.Snapshot, st.Snapshot) && meta.HeadSymbolic == st.DefaultBranch {
			head, herr := gitx.HeadSymbolic(ctx, r, mirrorDir)
			actualHash, err := gitx.RefsHash(ctx, r, mirrorDir)
			if herr == nil && err == nil && head == "refs/heads/"+st.DefaultBranch && actualHash == meta.RefsHash && gitx.IsValidMirror(ctx, r, mirrorDir) {
				cache.TouchMeta(metaPath, time.Now())
				return nil
			}
		}
	}

	if err := MaterializeMirror(ctx, r, layout.HooksDir, mirrorDir, opts.Backend, opts.Name, st); err != nil {
		return err
	}
	targetRefs := map[string]string{}
	if st.Snapshot != nil {
		// Reload refs for marker; MaterializeMirror already validated snapshot.
		b, rerr := loadSnapshotFromCloud(ctx, opts.Backend, opts.Name, st)
		if rerr != nil {
			return rerr
		}
		for k, v := range b.Refs {
			targetRefs[k] = v
		}
	}
	meta := cache.MirrorMeta{
		Generation: st.Generation, Snapshot: st.Snapshot, HeadSymbolic: st.DefaultBranch, RefsHash: gitx.HashRefs(targetRefs),
	}
	if err := cache.WriteMirrorMeta(metaPath, meta); err != nil {
		return fmt.Errorf("write mirror marker: %w", err)
	}
	return nil
}

func loadSnapshotFromCloud(ctx context.Context, b storage.Backend, name string, st *format.State) (*format.Snapshot, error) {
	if st.Snapshot == nil {
		return nil, nil
	}
	data, err := readObjectLimited(ctx, b, repoPrefix(name)+*st.Snapshot, maxSnapshotBytes)
	if err != nil {
		return nil, fmt.Errorf("load snapshot %s: %w", *st.Snapshot, err)
	}
	var snap format.Snapshot
	if err := format.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("parse snapshot %s: %w", *st.Snapshot, err)
	}
	if err := format.ValidateSnapshotObjectFormat(&snap, st.ObjectFormat); err != nil {
		return nil, fmt.Errorf("invalid snapshot %s: %w", *st.Snapshot, err)
	}
	if snap.Generation != st.Generation {
		return nil, fmt.Errorf("snapshot generation %d does not match state generation %d", snap.Generation, st.Generation)
	}
	return &snap, nil
}

// MaterializeMirror builds a complete bare mirror at destDir from the flat
// cloud layout, replacing destDir atomically on success.
func MaterializeMirror(ctx context.Context, r *gitx.Runner, hooksDir, destDir string, b storage.Backend, name string, st *format.State) error {
	if st == nil {
		return errors.New("materialize mirror: nil state")
	}
	if err := format.ValidateState(st); err != nil {
		return fmt.Errorf("materialize mirror: invalid state: %w", err)
	}
	snap, err := loadSnapshotFromCloud(ctx, b, name, st)
	if err != nil {
		return err
	}
	targetRefs := map[string]string{}
	if snap != nil {
		for k, v := range snap.Refs {
			targetRefs[k] = v
		}
	}
	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	workDir, err := os.MkdirTemp(parent, ".sync-*")
	if err != nil {
		return err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(workDir)
		}
	}()
	if err := gitx.InitMirror(ctx, r, workDir, st.ObjectFormat, st.DefaultBranch, hooksDir); err != nil {
		return fmt.Errorf("init temp mirror: %w", err)
	}
	if snap != nil {
		prefix := repoPrefix(name)
		for _, o := range snap.Objects {
			key := prefix + "objects/" + o.OID
			data, err := getBytesWithRetry(ctx, b, key, maxObjectBytes)
			if err != nil {
				return fmt.Errorf("download object %s: %w", o.OID, err)
			}
			typ, oid, _, err := gitx.VerifyLooseObject(data, st.ObjectFormat)
			if err != nil {
				return fmt.Errorf("object %s is corrupt: %w", o.OID, err)
			}
			if oid != o.OID || typ != o.Type {
				return fmt.Errorf("object %s mismatch: got %s %s", o.OID, typ, oid)
			}
			if err := gitx.WriteLooseObject(workDir, oid, data); err != nil {
				return err
			}
		}
		for _, bl := range snap.Blobs {
			key := prefix + "blobs/" + bl.OID
			if err := downloadBlob(ctx, b, key, workDir, bl, st.ObjectFormat); err != nil {
				return fmt.Errorf("download blob %s: %w", bl.OID, err)
			}
		}
	}
	if err := gitx.SyncRefs(ctx, r, workDir, targetRefs, st.DefaultBranch); err != nil {
		return fmt.Errorf("sync refs: %w", err)
	}
	if err := gitx.EnforceMirrorConfig(ctx, r, workDir, st.DefaultBranch, hooksDir); err != nil {
		return fmt.Errorf("enforce mirror config: %w", err)
	}
	// Swap directory: rename old aside, move new in, remove old.
	oldDir := destDir + ".old"
	_ = os.RemoveAll(oldDir)
	if _, err := os.Stat(destDir); err == nil {
		if err := os.Rename(destDir, oldDir); err != nil {
			return fmt.Errorf("move old mirror: %w", err)
		}
	}
	if err := os.Rename(workDir, destDir); err != nil {
		_ = os.Rename(oldDir, destDir)
		return fmt.Errorf("activate mirror: %w", err)
	}
	_ = os.RemoveAll(oldDir)
	success = true
	return nil
}

func readObjectLimited(ctx context.Context, b storage.Backend, key string, limit int64) ([]byte, error) {
	rc, _, err := b.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("object %s exceeds %d bytes", key, limit)
	}
	return data, nil
}

func getBytesWithRetry(ctx context.Context, b storage.Backend, key string, limit int64) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		data, err := readObjectLimited(ctx, b, key, limit)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if !errors.Is(err, storage.ErrTransient) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
		}
	}
	return nil, lastErr
}

func downloadBlob(ctx context.Context, b storage.Backend, key, gitDir string, ref format.BlobRef, objectFormat string) error {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		rc, _, err := b.Get(ctx, key)
		if err != nil {
			lastErr = err
			if !errors.Is(err, storage.ErrTransient) {
				return err
			}
		} else {
			werr := gitx.WriteLooseBlobFromReader(ctx, gitDir, ref.OID, ref.Size, rc, objectFormat)
			_ = rc.Close()
			if werr == nil {
				return nil
			}
			lastErr = werr
			if !errors.Is(werr, storage.ErrTransient) && !errors.Is(werr, io.ErrUnexpectedEOF) {
				return werr
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
		}
	}
	return lastErr
}

// MirrorRefsHash is a small helper for callers that need the mirror ref hash.
func MirrorRefsHash(ctx context.Context, r *gitx.Runner, mirrorDir string) (string, error) {
	return gitx.RefsHash(ctx, r, mirrorDir)
}

// RepoObjectKey returns repos/<name>/<rel>.
func RepoObjectKey(name, rel string) string {
	return repoPrefix(name) + strings.TrimPrefix(rel, "/")
}
