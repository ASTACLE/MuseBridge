package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/exec"
)

// Dashboard "最近运行" reads GET /local/v1/jobs. The job store is
// in-memory, so every gateway restart (each deploy) used to blank
// the list even though the audit log still held the runs. The
// handler must merge audit exec history back in, dedupe against
// live jobs, and tell a real empty apart from a history read
// failure.

func jobsTestServer(t *testing.T) (*Server, *audit.Logger, string) {
	t.Helper()
	dir := t.TempDir()
	aud, err := audit.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { aud.Close() })
	s := &Server{
		jobs:   exec.NewJobStore(),
		audit:  aud,
		runner: exec.NewRunner("", nil, nil),
	}
	return s, aud, dir
}

func callLocalJobs(t *testing.T, s *Server) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.localJobsHandler(rec, httptest.NewRequest(http.MethodGet, "/local/v1/jobs", nil))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("bad JSON %q: %v", rec.Body.String(), err)
	}
	return rec.Code, out
}

func jobViews(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["jobs"].([]any)
	if !ok {
		t.Fatalf("jobs missing/not a list: %v", out)
	}
	views := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		v, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("job view not an object: %v", r)
		}
		views = append(views, v)
	}
	return views
}

// Restart scenario: empty in-memory store, audit still has the
// run, buried under later token_auth noise (every authenticated
// call writes one). The run must come back, newest first.
func TestLocalJobsRestoresAuditHistoryAfterRestart(t *testing.T) {
	s, aud, _ := jobsTestServer(t)
	aud.Log("tok1", audit.OpExecStart, "job job_old1 echo hello", "started")
	aud.Log("tok1", audit.OpExecEnd, "job job_old1 exit 0", "done")
	aud.Log("tok1", audit.OpExecStart, "job job_old2 badcmd --x", "started")
	aud.Log("tok1", audit.OpExecEnd, "job job_old2 exit 3", "failed")
	for i := 0; i < 600; i++ {
		aud.Log("tok1", audit.OpTokenAuth, "GET /api/v1/roots", "ok")
	}

	code, out := callLocalJobs(t, s)
	if code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	views := jobViews(t, out)
	if len(views) != 2 {
		t.Fatalf("want 2 restored jobs, got %v", views)
	}
	if views[0]["job_id"] != "job_old2" || views[0]["status"] != "failed" ||
		views[0]["command"] != "badcmd --x" || views[0]["source"] != "audit" {
		t.Fatalf("newest restored job wrong: %v", views[0])
	}
	if views[0]["exit_code"] != float64(3) {
		t.Fatalf("exit_code wrong: %v", views[0])
	}
	if views[1]["job_id"] != "job_old1" || views[1]["status"] != "done" ||
		views[1]["command"] != "echo hello" || views[1]["token_id"] != "tok1" {
		t.Fatalf("older restored job wrong: %v", views[1])
	}
	if views[1]["created_at"] == "" || views[1]["created_at"] == nil {
		t.Fatalf("created_at missing: %v", views[1])
	}
}

// A job still in memory must not be duplicated by its audit
// entries; the live view wins.
func TestLocalJobsDedupesMemoryAgainstAudit(t *testing.T) {
	s, aud, _ := jobsTestServer(t)
	job, err := s.jobs.Add(&exec.Job{TokenID: "tok1", Mode: "powershell", Command: "echo live"})
	if err != nil {
		t.Fatal(err)
	}
	aud.Log("tok1", audit.OpExecStart, "job "+job.ID+" echo live", "started")

	code, out := callLocalJobs(t, s)
	if code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	views := jobViews(t, out)
	if len(views) != 1 || views[0]["job_id"] != job.ID || views[0]["source"] != "memory" {
		t.Fatalf("want single live job, got %v", views)
	}
}

// Truly nothing ran: 200 with an empty (non-null) list, so the UI
// can say "还没有运行记录" instead of an error.
func TestLocalJobsTrueEmpty(t *testing.T) {
	s, aud, _ := jobsTestServer(t)
	aud.Log("tok1", audit.OpTokenAuth, "GET /api/v1/roots", "ok")
	code, out := callLocalJobs(t, s)
	if code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	if views := jobViews(t, out); len(views) != 0 {
		t.Fatalf("want empty, got %v", views)
	}
}

// History unreadable + nothing live: that is NOT "no runs", it is
// a failure and must surface as 500 so the UI shows its error
// state. With a live job present the live list still answers, but
// carries history_error so the gap is visible, not silent.
func TestLocalJobsHistoryErrorDistinguished(t *testing.T) {
	s, aud, dir := jobsTestServer(t)
	aud.Close()
	if err := os.Remove(filepath.Join(dir, "audit.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "audit.log"), 0o700); err != nil {
		t.Fatal(err)
	}

	code, out := callLocalJobs(t, s)
	if code != http.StatusInternalServerError {
		t.Fatalf("empty+history-error must be 500, got %d %v", code, out)
	}

	if _, err := s.jobs.Add(&exec.Job{TokenID: "tok1", Mode: "powershell", Command: "echo live"}); err != nil {
		t.Fatal(err)
	}
	code, out = callLocalJobs(t, s)
	if code != http.StatusOK {
		t.Fatalf("live jobs must still answer, got %d %v", code, out)
	}
	if views := jobViews(t, out); len(views) != 1 {
		t.Fatalf("want live job, got %v", views)
	}
	if he, _ := out["history_error"].(string); he == "" {
		t.Fatalf("history_error must be reported, got %v", out)
	}
}

// A launcher/sandbox failure is audited as exec_end result
// "launcher_error"; the dashboard view must map it to status
// failed with launcher_error=true, not surface the raw result
// as an unknown status.
func TestLocalJobsLauncherErrorMapsToFailed(t *testing.T) {
	s, aud, _ := jobsTestServer(t)
	aud.Log("tok1", audit.OpExecStart, "job job_le echo hi", "started")
	aud.Log("tok1", audit.OpExecEnd, "job job_le exit 1", "launcher_error")
	code, out := callLocalJobs(t, s)
	if code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	views := jobViews(t, out)
	if len(views) != 1 || views[0]["status"] != "failed" || views[0]["launcher_error"] != true {
		t.Fatalf("launcher_error view wrong: %v", views)
	}
}
