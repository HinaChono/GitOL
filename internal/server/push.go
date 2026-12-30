package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
)

type boundedBuffer struct {
	buf      bytes.Buffer
	max      int
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.overflow = true
		return 0, errors.New("receive-pack output limit exceeded")
	}
	return b.buf.Write(p)
}

type exceededReader struct {
	r        io.Reader
	exceeded *atomic.Bool
}

func (e *exceededReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			e.exceeded.Store(true)
		}
	}
	return n, err
}

func relayReceivePack(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handlePush receives a Git push into the durable local working repository,
// stages changed blobs/objects/tree indexes in the per-cloud background queue,
// and returns success as soon as the local commit and queue metadata are
// durable. Cloud uploads happen one file at a time in the background and are
// verified by read-back before staged files are deleted.
func (a *App) handlePush(w http.ResponseWriter, r *http.Request, meta *LocalRepoMeta) {
	ctx := r.Context()
	stdin, exceeded, closeIn, err := openRequestBodyLimited(r, w, a.maxPush)
	if err != nil {
		switch {
		case errors.Is(err, errRequestBodyTooLarge):
			http.Error(w, "push exceeds max_push_bytes", http.StatusRequestEntityTooLarge)
		case errors.Is(err, errUnsupportedEncoding):
			http.Error(w, "unsupported content encoding", http.StatusUnsupportedMediaType)
		default:
			http.Error(w, "invalid gzip request body", http.StatusBadRequest)
		}
		return
	}
	defer closeIn()

	unlock := a.repos.LockRepo(meta.RepoID)
	defer unlock()
	gitDir, err := a.repos.ensureLocalGitLocked(ctx, meta)
	if err != nil {
		status, msg := gitCloudStatus(err)
		a.log.Warn("push ensure local repo failed", "repo", meta.RepoID, "err", err)
		http.Error(w, msg, status)
		return
	}
	if err := a.repos.ensureQueueBaselineLocked(ctx, meta); err != nil {
		a.log.Error("ensure queue baseline failed", "repo", meta.RepoID, "err", err)
		http.Error(w, "push staging failed", http.StatusInternalServerError)
		return
	}
	oldRefs, err := gitx.ListMirrorRefs(ctx, a.git, gitDir)
	if err != nil {
		http.Error(w, "push staging failed", http.StatusInternalServerError)
		return
	}

	recFile, err := os.CreateTemp(a.cache.TmpDir, "pushrec-*")
	if err != nil {
		http.Error(w, "push staging failed", http.StatusInternalServerError)
		return
	}
	recPath := recFile.Name()
	_ = recFile.Close()
	defer os.Remove(recPath)

	env := append([]string{"GITOL_DEFAULT_BRANCH=" + meta.DefaultBranch, "GITOL_PUSH_RECORD=" + recPath}, a.protocolEnv(r)...)
	cmd := a.git.Command(ctx, gitDir, env, "receive-pack", "--stateless-rpc", gitDir)
	cmd.Stdin = stdin
	outBuf := &boundedBuffer{max: 8 << 20}
	var errBuf bytes.Buffer
	cmd.Stdout = outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	if exceeded.Load() {
		http.Error(w, "push exceeds max_push_bytes", http.StatusRequestEntityTooLarge)
		return
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return
		}
		a.log.Warn("git receive-pack failed", "repo", meta.RepoID, "err", runErr, "stderr", truncateLog(errBuf.String(), 500))
		http.Error(w, "git receive-pack failed", http.StatusInternalServerError)
		return
	}
	if outBuf.overflow {
		http.Error(w, "git receive-pack output too large", http.StatusInternalServerError)
		return
	}
	recData, err := os.ReadFile(recPath)
	if err != nil {
		http.Error(w, "push staging failed", http.StatusInternalServerError)
		return
	}
	updates, err := gitx.ParsePushRecord(recData)
	if err != nil {
		a.log.Warn("malformed push record", "repo", meta.RepoID, "err", err)
		http.Error(w, "push staging failed", http.StatusInternalServerError)
		return
	}
	if len(updates) == 0 {
		relayReceivePack(w, outBuf.buf.Bytes())
		return
	}
	newRefs, err := gitx.ListMirrorRefs(ctx, a.git, gitDir)
	if err != nil {
		http.Error(w, "push failed: list refs", http.StatusInternalServerError)
		return
	}
	if err := gitx.ValidateRefs(newRefs); err != nil {
		_ = gitx.SyncRefs(ctx, a.git, gitDir, oldRefs, meta.DefaultBranch)
		a.log.Error("invalid refs after receive-pack", "repo", meta.RepoID, "err", err)
		http.Error(w, "push failed: ref policy", http.StatusInternalServerError)
		return
	}
	if err := a.repos.enqueueLocalChangeLocked(ctx, meta, format.ReasonPush, ""); err != nil {
		_ = gitx.SyncRefs(ctx, a.git, gitDir, oldRefs, meta.DefaultBranch)
		a.log.Error("enqueue push failed", "repo", meta.RepoID, "err", err)
		http.Error(w, "push failed: local queue staging", http.StatusInternalServerError)
		return
	}
	meta.UpdatedAt = a.now().UTC()
	_ = a.repos.saveMetaLocked(meta)
	a.repos.emitRepoEvent(meta.RepoID, "", "pushed")
	relayReceivePack(w, outBuf.buf.Bytes())
}

var _ = fmt.Sprintf
var _ = time.Second
