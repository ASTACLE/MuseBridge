package audit

import "testing"

// TailOps filters before it limits: token_auth lines (one per
// authenticated call) written after the exec entries must not
// push them out of the result the way Tail(limit)-then-filter did.
func TestTailOpsFiltersBeforeLimit(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("tok1", OpExecStart, "job job_1 echo hi", "started")
	l.Log("tok1", OpExecEnd, "job job_1 exit 0", "done")
	for i := 0; i < 2000; i++ {
		l.Log("tok1", OpTokenAuth, "GET /api/v1/roots", "ok")
	}
	got, err := l.TailOps(10, OpExecStart, OpExecEnd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Op != OpExecStart || got[1].Op != OpExecEnd {
		t.Fatalf("exec entries buried by auth noise: %+v", got)
	}
	// Limit still applies to matches, newest kept, oldest first.
	l.Log("tok1", OpExecStart, "job job_2 echo yo", "started")
	got, err = l.TailOps(2, OpExecStart, OpExecEnd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Detail != "job job_1 exit 0" || got[1].Detail != "job job_2 echo yo" {
		t.Fatalf("TailOps limit/order wrong: %+v", got)
	}
}

// TailOps spans rotated files like Tail.
func TestTailOpsSpansRotation(t *testing.T) {
	dir := t.TempDir()
	l, err := newWithLimits(dir, 2048, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("tok1", OpExecStart, "job job_old echo old", "started")
	for i := 0; i < 30; i++ {
		l.Log("tok1", OpTokenAuth, "GET /api/v1/roots padding-padding", "ok")
	}
	got, err := l.TailOps(10, OpExecStart)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Detail != "job job_old echo old" {
		t.Fatalf("rotated exec entry not found: %+v", got)
	}
}

// The scan window is bounded per file: matches buried under
// more than maxTailOpsScanLines noise lines are not returned
// (bounded work under the log mutex; the dashboard polls this),
// while matches inside the window still are.
func TestTailOpsScanWindowBounded(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("tok1", OpExecStart, "job job_buried echo hi", "started")
	for i := 0; i < maxTailOpsScanLines+100; i++ {
		l.Log("tok1", OpTokenAuth, "GET /api/v1/roots", "ok")
	}
	got, err := l.TailOps(10, OpExecStart)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("scan exceeded its window: %+v", got)
	}
	l.Log("tok1", OpExecStart, "job job_recent echo hi", "started")
	got, err = l.TailOps(10, OpExecStart)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Detail != "job job_recent echo hi" {
		t.Fatalf("recent match inside window missed: %+v", got)
	}
}
