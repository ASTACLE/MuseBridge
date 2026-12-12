package exec

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Guard: lockedBuffer caps at 1 MiB keeping the tail, marks the
// truncation, and never short-writes (the child must not block
// or die because its output was dropped).
func TestLockedBufferCapsKeepingTail(t *testing.T) {
	var b lockedBuffer
	chunk := strings.Repeat("a", 64<<10)
	for i := 0; i < 40; i++ { // 2.5 MiB total
		n, err := b.Write([]byte(chunk))
		if err != nil || n != len(chunk) {
			t.Fatalf("write %d: n=%d err=%v", i, n, err)
		}
	}
	if n, err := b.Write([]byte("TAIL-MARKER")); err != nil || n != len("TAIL-MARKER") {
		t.Fatalf("tail write: n=%d err=%v", n, err)
	}
	out := b.String()
	if len(out) > maxOutputBytes {
		t.Fatalf("buffer exceeded cap: %d > %d", len(out), maxOutputBytes)
	}
	if !strings.HasPrefix(out, truncationMarker) {
		t.Fatalf("truncation not marked: %.60q", out)
	}
	if !strings.HasSuffix(out, "TAIL-MARKER") {
		t.Fatal("tail not kept")
	}

	// One write larger than the whole cap keeps only its tail.
	var big lockedBuffer
	huge := strings.Repeat("b", 2*maxOutputBytes) + "END"
	if n, err := big.Write([]byte(huge)); err != nil || n != len(huge) {
		t.Fatalf("huge write: n=%d err=%v", n, err)
	}
	out = big.String()
	if len(out) > maxOutputBytes || !strings.HasSuffix(out, "END") || !strings.HasPrefix(out, truncationMarker) {
		t.Fatalf("huge write not capped to marked tail: len=%d", len(out))
	}

	// Under the cap: untouched, no marker.
	var small lockedBuffer
	_, _ = small.Write([]byte("hello"))
	if small.String() != "hello" {
		t.Fatalf("small output altered: %q", small.String())
	}
}

// Guard: results are evicted oldest-terminal-first past
// maxResults, running jobs are never evicted, and finish
// releases the live output buffers.
func TestRunnerEvictsOldResultsAndReleasesBuffers(t *testing.T) {
	r := NewRunner("", nil, nil)
	base := time.Now().UTC().Add(-time.Hour) // past, so staggered times stay ordered
	for i := 0; i < maxResults+20; i++ {
		id := fmt.Sprintf("job-%d", i)
		res := &Result{JobID: id, Status: StatusRunning, StartedAt: base.Add(time.Duration(i) * time.Second),
			stdout: &lockedBuffer{}, stderr: &lockedBuffer{}}
		r.results[id] = res
		r.finish(&Job{ID: id}, res, StatusDone, nil, "out", false)
		if res.stdout != nil || res.stderr != nil {
			t.Fatalf("finish kept buffer references for %s", id)
		}
		// Stagger FinishedAt so eviction order is deterministic
		// (finish stamps wall-clock now for all of them).
		res.FinishedAt = base.Add(time.Duration(i) * time.Second)
		r.mu.Lock()
		r.pruneLocked()
		r.mu.Unlock()
	}
	if len(r.results) != maxResults {
		t.Fatalf("results not capped: %d > %d", len(r.results), maxResults)
	}
	if r.Get("job-0") != nil || r.Get("job-19") != nil {
		t.Fatal("oldest terminal results were not evicted first")
	}
	if r.Get(fmt.Sprintf("job-%d", maxResults+19)) == nil {
		t.Fatal("newest result missing")
	}

	// Running jobs survive pruning even past the cap.
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("run-%d", i)
		r.results[id] = &Result{JobID: id, Status: StatusRunning, StartedAt: base}
	}
	r.mu.Lock()
	r.pruneLocked()
	r.mu.Unlock()
	for i := 0; i < 5; i++ {
		if r.Get(fmt.Sprintf("run-%d", i)) == nil {
			t.Fatalf("running job run-%d evicted", i)
		}
	}
	if len(r.results) != maxResults {
		t.Fatalf("after running-job prune: %d results, want %d", len(r.results), maxResults)
	}
}
