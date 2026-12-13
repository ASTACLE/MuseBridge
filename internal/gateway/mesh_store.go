package gateway

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// Mesh job queue persistence. The queue used to live only in memory:
// an MB restart dropped every queued matrix job and the startup spool
// sweep deleted relayed files with them. Jobs now persist to
// <DataDir>/mesh-jobs.json (same atomic temp+rename write and 0600
// mode as the token store, via internal/atomicfile) on every state
// change, and startup restores them:
//
//   - pending / pending_approval jobs resume as-is;
//   - running jobs go back to pending (MB or the node died mid-job;
//     same requeue the claim path already applied after 5 minutes, so
//     a job may run twice — handlers must stay idempotent);
//   - a file job whose spool file is gone is marked failed instead of
//     staying claimable with nothing to download;
//   - spool files no live job references (including half-finished
//     upload-* temps) are orphans and are removed;
//   - finished jobs older than the 7-day retention window are pruned.
//
// A corrupt jobs file never blocks startup: it is quarantined next to
// the original for inspection and the queue starts empty.

func errMeshJobsVersion(v int) error {
	return fmt.Errorf("unsupported mesh jobs file version %d (want 1)", v)
}

type meshJobsFile struct {
	Version int        `json:"version"`
	Jobs    []*meshJob `json:"jobs"`
}

func (s *Server) meshJobsPath() string {
	return filepath.Join(s.cfg.DataDir, "mesh-jobs.json")
}

// loadMeshStore builds the store from disk. Called once via ensureMesh.
func (s *Server) loadMeshStore() *meshStore {
	store := &meshStore{
		jobs:      map[string]*meshJob{},
		path:      s.meshJobsPath(),
		limits:    meshLimitsFromEnv(),
		transfers: newTransferLimiter(),
	}
	changed := store.loadFromDisk()
	if s.reconcileMeshSpool(store) {
		changed = true
	}
	if changed {
		store.mu.Lock()
		if err := store.persistLocked(); err != nil {
			log.Printf("musebridge: persist mesh jobs after startup recovery: %v", err)
		}
		store.mu.Unlock()
	}
	return store
}

// loadFromDisk reads the jobs file into the store. It reports whether
// recovery changed anything (pruned/requeued/quarantined) so the
// caller can write the healed state back.
func (st *meshStore) loadFromDisk() bool {
	data, err := os.ReadFile(st.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("musebridge: read mesh jobs file: %v (starting with empty queue)", err)
		}
		return false
	}
	var f meshJobsFile
	err = json.Unmarshal(data, &f)
	if err == nil && f.Version != 1 {
		// Unknown format version: never guess at semantics a newer
		// (or older) build wrote. Quarantine like corruption.
		err = errMeshJobsVersion(f.Version)
	}
	if err != nil {
		quarantine := st.path + ".corrupt-" + time.Now().Format("20060102-150405")
		if rerr := os.Rename(st.path, quarantine); rerr != nil {
			log.Printf("musebridge: mesh jobs file corrupt (%v) and quarantine failed: %v", err, rerr)
		} else {
			log.Printf("musebridge: mesh jobs file corrupt (%v); quarantined to %s, queue starts empty", err, quarantine)
		}
		return true
	}
	changed := false
	cutoff := time.Now().Add(-meshJobRetention)
	for _, j := range f.Jobs {
		if j == nil || j.ID == "" {
			changed = true
			continue
		}
		if _, dup := st.jobs[j.ID]; dup {
			// Duplicate IDs would silently overwrite a job; keep
			// the first record and heal the file on write-back.
			log.Printf("musebridge: duplicate mesh job id %s in jobs file, keeping first", j.ID)
			changed = true
			continue
		}
		if j.Status == meshRunning {
			j.Status = meshPending
			j.UpdatedAt = time.Now()
			changed = true
		}
		if j.UpdatedAt.Before(cutoff) && !meshJobActive(j.Status) {
			changed = true
			continue
		}
		st.jobs[j.ID] = j
	}
	return changed
}

func meshJobActive(status string) bool {
	return status == meshPending || status == meshPendingApproval || status == meshRunning
}

// reconcileMeshSpool makes spool files and job records agree after a
// restart: unreferenced spool files are deleted, file jobs whose
// spool vanished are failed. Reports whether any job changed.
func (s *Server) reconcileMeshSpool(store *meshStore) bool {
	keep := map[string]bool{}
	changed := false
	for _, j := range store.jobs {
		if j.Kind != meshKindFile {
			continue
		}
		// Terminal file jobs have no download left to serve
		// (download requires running); their spool copies are
		// orphans for the sweep below. Only active jobs keep theirs.
		if !meshJobActive(j.Status) {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.meshSpoolDir(), j.ID)); err != nil {
			if meshJobActive(j.Status) {
				j.Status = meshFailed
				j.Error = "spooled file lost before delivery (MB restart)"
				j.UpdatedAt = time.Now()
				changed = true
			}
			continue
		}
		keep[j.ID] = true
	}
	if entries, err := os.ReadDir(s.meshSpoolDir()); err == nil {
		for _, e := range entries {
			if !keep[e.Name()] {
				_ = os.Remove(filepath.Join(s.meshSpoolDir(), e.Name()))
			}
		}
	}
	return changed
}

// persistLocked writes the whole queue atomically. Caller holds mu.
// The queue is small (bounded by the per-node cap and retention), so
// a full snapshot per mutation is cheaper than a journal to replay.
func (st *meshStore) persistLocked() error {
	if st.path == "" {
		return nil // unit-constructed store without a data dir
	}
	jobs := make([]*meshJob, 0, len(st.jobs))
	for _, j := range st.jobs {
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].CreatedAt.Before(jobs[k].CreatedAt) })
	data, err := json.MarshalIndent(meshJobsFile{Version: 1, Jobs: jobs}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(st.path, data, 0o600)
}
