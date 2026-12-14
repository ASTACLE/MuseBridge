package exec

import (
	"encoding/json"
	"fmt"
	osexec "os/exec"
	"sync"
	"testing"
	"time"
)

// Runner result race regression (second review): Start used to
// publish res.stdout/stderr/sandboxStatusFile outside Runner.mu
// while Get read them under it, and finish wrote res.Sandbox
// before taking the lock. Run with -race: concurrent
// Start/Get/Cancel must be clean and the job must end terminal.
func TestRunnerConcurrentStartGetCancel(t *testing.T) {
	for round := 0; round < 20; round++ {
		r := NewRunner("/nonexistent/musebridge-launcher", nil, nil)
		job := &Job{ID: fmt.Sprintf("job-%d", round), Mode: "direct", Program: "echo", TimeoutSec: 5}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Start(job)
		}()
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 50; j++ {
					if res := r.Get(job.ID); res != nil {
						_, _ = json.Marshal(res)
					}
					r.Cancel(job.ID)
				}
			}()
		}
		wg.Wait()
		res := r.Get(job.ID)
		if res == nil || !IsTerminal(res.Status) {
			t.Fatalf("round %d: result not terminal: %+v", round, res)
		}
	}
}

// Concurrent finish calls: only the first terminal transition
// lands; later ones must not overwrite status/output or
// re-notify. Get snapshots racing finish must stay consistent.
func TestRunnerFinishOnlyOnce(t *testing.T) {
	var mu sync.Mutex
	notified := 0
	r := &Runner{
		results: map[string]*Result{},
		cmds:    map[string]*osexec.Cmd{},
		notify: func() {
			mu.Lock()
			notified++
			mu.Unlock()
		},
	}
	job := &Job{ID: "job-x"}
	res := &Result{JobID: job.ID, Status: StatusRunning, StartedAt: time.Now().UTC(),
		stdout: &lockedBuffer{}, stderr: &lockedBuffer{}}
	r.results[job.ID] = res
	code := 0
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r.finish(job, res, StatusDone, &code, fmt.Sprintf("out-%d", i), false)
		}(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if snap := r.Get(job.ID); snap != nil {
					_, _ = json.Marshal(snap)
				}
			}
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if notified != 1 {
		t.Fatalf("finish notified %d times, want exactly 1", notified)
	}
	if snap := r.Get(job.ID); snap.Status != StatusDone || snap.ExitCode == nil || *snap.ExitCode != 0 {
		t.Fatalf("terminal snapshot wrong: %+v", snap)
	}
}

// JobStore/Result snapshots are deep copies: mutating a handed
// -out job or result must not rewrite stored state (handlers
// marshal these outside the locks).
func TestJobAndResultSnapshotIsolation(t *testing.T) {
	store := NewJobStore()
	in := &Job{Mode: "direct", Program: "echo", Args: []string{"a"}, NetAllow: []string{"x"}}
	added, err := store.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Args[0] = "mutated-input"
	added.Args[0] = "mutated-returned"
	added.NetAllow[0] = "mutated"
	snap := store.Snapshot(added.ID)
	if snap.Args[0] != "a" || snap.NetAllow[0] != "x" {
		t.Fatalf("stored job aliased caller/returned slices: %+v", snap)
	}
	snap.Args[0] = "mutated-snapshot"
	if again := store.Recent(1)[0]; again.Args[0] != "a" {
		t.Fatalf("snapshot mutation leaked into store: %+v", again)
	}

	code := 3
	res := &Result{JobID: "j", Status: StatusDone, ExitCode: &code,
		Sandbox: &SandboxStatus{Enabled: true, Enforced: []string{"e"}, NotEnforced: []string{"n"}}}
	cp := res.Snapshot()
	*cp.ExitCode = 9
	cp.Sandbox.Enforced[0] = "mutated"
	cp.Sandbox.NotEnforced[0] = "mutated"
	if *res.ExitCode != 3 || res.Sandbox.Enforced[0] != "e" || res.Sandbox.NotEnforced[0] != "n" {
		t.Fatalf("result snapshot aliased stored state: %+v", res)
	}
}
