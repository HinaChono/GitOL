package txn

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
)

// CreateRepoParams are inputs for atomic repository creation.
type CreateRepoParams struct {
	RepoID        string
	Owner         string
	Name          string
	Description   string
	DefaultBranch string
	ObjectFormat  string
}

// CreateRepo creates an empty repository using the storage's coordination mode.
// state.json creation is the single commit point; no metadata or empty snapshot
// objects are written beforehand. Incomplete/corrupt residue is never reused.
func (m *Manager) CreateRepo(ctx context.Context, storageID string, p CreateRepoParams) (*format.State, error) {
	if err := format.ValidateOwner(p.Owner); err != nil {
		return nil, err
	}
	if err := format.ValidateRepoName(p.Name); err != nil {
		return nil, err
	}
	if p.RepoID == "" {
		id, err := format.NewRepoID()
		if err != nil {
			return nil, err
		}
		p.RepoID = id
	}
	if err := format.ValidateRepoID(p.RepoID); err != nil {
		return nil, err
	}
	if p.DefaultBranch == "" {
		p.DefaultBranch = "main"
	}
	if p.ObjectFormat == "" {
		p.ObjectFormat = format.ObjectFormatSHA1
	}
	initial := format.NewState(p.RepoID, p.Owner, p.Name, p.Description, p.DefaultBranch, p.ObjectFormat, m.nowUTC())
	if err := format.ValidateState(&initial); err != nil {
		return nil, err
	}
	mode, err := m.store.EnsureWritable(ctx, storageID)
	if err != nil {
		return nil, err
	}
	b, err := m.store.Backend(storageID)
	if err != nil {
		return nil, err
	}
	data, err := format.Marshal(initial)
	if err != nil {
		return nil, err
	}
	key := StateKey(p.Name)
	repoDir := RepoPrefix(p.Name)
	repoDir = repoDir[:len(repoDir)-1] // "repos/<name>"

	putPlain := func() (*format.State, error) {
		if _, err := putBytes(ctx, b, key, data, nil); err != nil {
			return nil, err
		}
		return &initial, nil
	}

	switch mode {
	case storage.ModeCAS:
		if _, err := putBytes(ctx, b, key, data, &storage.Precondition{IfNoneMatch: "*"}); err == nil {
			return &initial, nil
		} else if errors.Is(err, storage.ErrPreconditionFailed) {
			_, _, rerr := ReadState(ctx, b, p.Name)
			switch {
			case rerr == nil:
				return nil, ErrRepoExists
			case errors.Is(rerr, ErrRepoCorrupt):
				return nil, ErrRepoCorrupt
			case errors.Is(rerr, ErrRepoNotFound):
				return nil, ErrConflict
			default:
				return nil, rerr
			}
		} else {
			return nil, err
		}
	case storage.ModeServerLock:
		if err := b.MkdirExclusive(ctx, repoDir); err != nil {
			if errors.Is(err, storage.ErrAlreadyExists) {
				return nil, m.classifyExistingDuringCreate(ctx, b, p.Name)
			}
			if errors.Is(err, storage.ErrUnsupported) {
				return nil, fmt.Errorf("server-lock creation requires exclusive MKCOL: %w", storage.ErrUnsupported)
			}
			return nil, err
		}
		return putPlain()
	case storage.ModeSingleWriter:
		err := b.MkdirExclusive(ctx, repoDir)
		switch {
		case err == nil:
			return putPlain()
		case errors.Is(err, storage.ErrAlreadyExists):
			return nil, m.classifyExistingDuringCreate(ctx, b, p.Name)
		case errors.Is(err, storage.ErrUnsupported):
			// No directory primitive (e.g. plain S3-like without conditional writes):
			// check for an existing state, then write once under the single-writer assumption.
			_, _, rerr := ReadState(ctx, b, p.Name)
			switch {
			case rerr == nil:
				return nil, ErrRepoExists
			case errors.Is(rerr, ErrRepoCorrupt):
				return nil, ErrRepoCorrupt
			case errors.Is(rerr, ErrRepoNotFound):
				return putPlain()
			default:
				return nil, rerr
			}
		default:
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported coordination mode %q", mode)
	}
}

// classifyExistingDuringCreate waits briefly for a concurrent creator to write
// state.json, then classifies the existing/incomplete residue.
func (m *Manager) classifyExistingDuringCreate(ctx context.Context, b storage.Backend, name string) error {
	deadline := time.Now().Add(m.createPollMax)
	for {
		_, _, rerr := ReadState(ctx, b, name)
		switch {
		case rerr == nil:
			return ErrRepoExists
		case errors.Is(rerr, ErrRepoCorrupt):
			return ErrRepoCorrupt
		case errors.Is(rerr, ErrRepoNotFound):
			if !time.Now().Before(deadline) {
				return ErrRepoIncomplete
			}
			if err := m.sleep(ctx, m.pollInterval); err != nil {
				return err
			}
		default:
			return rerr
		}
	}
}

// DeleteRepo hard-deletes a valid repository: acquire the write lease, capture
// the object set while the lease is held, delete state.json first (the repo
// disappears immediately), then remove the captured objects and the collection
// marker (WebDAV). A crash mid-way leaves an incomplete prefix that is ignored.
func (m *Manager) DeleteRepo(ctx context.Context, ref RepoRef, wait time.Duration) error {
	t, err := m.BeginWrite(ctx, ref, "delete", wait)
	if err != nil {
		return err
	}
	t.stopHeartbeat()
	t.mu.Lock()
	if t.lost {
		t.finished = true
		t.mu.Unlock()
		return ErrLeaseLost
	}
	mode := t.mode
	token := t.lockToken
	t.mu.Unlock()

	key := StateKey(ref.Name)
	// List while the lease is still held. After state.json is removed another
	// instance may immediately recreate the repository; sweeping a list taken
	// afterwards could delete objects belonging to that acknowledged new repo.
	objs, lerr := storage.ListAll(ctx, t.backend, RepoPrefix(ref.Name))
	if lerr != nil {
		_ = t.Abort(context.Background())
		return lerr
	}

	var delErr error
	if mode == storage.ModeServerLock {
		if cd, ok := t.backend.(storage.ConditionalDeleter); ok {
			delErr = cd.DeletePrecondition(ctx, key, &storage.Precondition{LockToken: token})
		} else {
			delErr = t.backend.Delete(ctx, key)
		}
	} else {
		delErr = t.backend.Delete(ctx, key)
	}
	if delErr != nil {
		_ = t.Abort(context.Background())
		return delErr
	}

	// state.json is gone: the repository is logically deleted. Finish the
	// transaction and release the server lock (if the backend still reports it).
	t.mu.Lock()
	t.finished = true
	t.lockToken = ""
	t.mu.Unlock()
	if mode == storage.ModeServerLock && token != "" {
		if locker, ok := t.backend.(storage.Locker); ok {
			_ = locker.Unlock(ctx, key, token)
		}
	}
	for _, o := range objs {
		if o.Key == key {
			continue
		}
		_ = t.backend.Delete(ctx, o.Key)
	}
	// WebDAV repositories are claimed with MKCOL; remove the collection marker
	// so the name can be reused immediately and residue cleanup is complete.
	if cd, ok := t.backend.(storage.CollectionDeleter); ok {
		_ = cd.DeleteCollection(ctx, repoDir(ref.Name))
	}
	return nil
}

func repoDir(name string) string {
	prefix := RepoPrefix(name)
	return prefix[:len(prefix)-1]
}

// CleanupRepoPrefix explicitly deletes all objects under repos/<name>/ for an
// incomplete or corrupt repository (including a WebDAV collection marker left
// by MKCOL). It refuses to clean a repository whose state.json is still valid.
func (m *Manager) CleanupRepoPrefix(ctx context.Context, ref RepoRef, backend storage.Backend) error {
	if err := format.ValidateRepoName(ref.Name); err != nil {
		return err
	}
	if _, _, err := ReadState(ctx, backend, ref.Name); err == nil {
		return fmt.Errorf("%w: repository is valid, use DeleteRepo", ErrRepoExists)
	} else if !errors.Is(err, ErrRepoCorrupt) && !errors.Is(err, ErrRepoNotFound) {
		return err
	}
	objs, err := storage.ListAll(ctx, backend, RepoPrefix(ref.Name))
	if err != nil {
		return err
	}
	var firstErr error
	for _, o := range objs {
		if derr := backend.Delete(ctx, o.Key); derr != nil && firstErr == nil {
			firstErr = derr
		}
	}
	if cd, ok := backend.(storage.CollectionDeleter); ok {
		if derr := cd.DeleteCollection(ctx, repoDir(ref.Name)); derr != nil && firstErr == nil {
			firstErr = derr
		}
	}
	return firstErr
}
