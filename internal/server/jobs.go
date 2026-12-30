package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"
)

// JobStatus values.
const (
	JobPending   = "pending"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
)

// Job is an asynchronous server task (GC, cache rebuild, ...).
type Job struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Result     any        `json:"result,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// jobManager tracks background jobs in memory (bounded history).
type jobManager struct {
	mu      sync.Mutex
	jobs    map[string]*Job
	order   []string
	maxKeep int
	now     func() time.Time
	hub     *eventHub
}

func newJobManager(now func() time.Time, hub *eventHub) *jobManager {
	if now == nil {
		now = time.Now
	}
	return &jobManager{jobs: map[string]*Job{}, maxKeep: 100, now: now, hub: hub}
}

func newJobID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "job_" + hex.EncodeToString(b)
}

// Submit starts fn asynchronously and returns the pending job snapshot.
func (jm *jobManager) Submit(jobType string, fn func(ctx context.Context) (any, error)) Job {
	id := newJobID()
	now := jm.now().UTC()
	j := &Job{ID: id, Type: jobType, Status: JobPending, CreatedAt: now}
	jm.mu.Lock()
	jm.jobs[id] = j
	jm.order = append(jm.order, id)
	for len(jm.order) > jm.maxKeep {
		old := jm.order[0]
		jm.order = jm.order[1:]
		delete(jm.jobs, old)
	}
	snap := *j
	jm.mu.Unlock()
	if jm.hub != nil {
		jm.hub.Broadcast("job.updated", snap)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		start := jm.now().UTC()
		jm.update(id, func(j *Job) {
			j.Status = JobRunning
			j.StartedAt = &start
		})
		res, err := fn(ctx)
		end := jm.now().UTC()
		jm.update(id, func(j *Job) {
			j.FinishedAt = &end
			if err != nil {
				j.Status = JobFailed
				j.Error = err.Error()
				return
			}
			j.Status = JobSucceeded
			j.Result = res
		})
	}()
	return snap
}

func (jm *jobManager) update(id string, mutate func(*Job)) {
	jm.mu.Lock()
	j, ok := jm.jobs[id]
	if ok {
		mutate(j)
	}
	var snap Job
	if ok {
		snap = *j
	}
	jm.mu.Unlock()
	if ok && jm.hub != nil {
		jm.hub.Broadcast("job.updated", snap)
	}
}

// Get returns a copy of a job.
func (jm *jobManager) Get(id string) (Job, bool) {
	jm.mu.Lock()
	defer jm.mu.Unlock()
	j, ok := jm.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

// ListRecent returns jobs newest first (up to maxKeep).
func (jm *jobManager) ListRecent() []Job {
	jm.mu.Lock()
	defer jm.mu.Unlock()
	out := make([]Job, 0, len(jm.jobs))
	for _, j := range jm.jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}
