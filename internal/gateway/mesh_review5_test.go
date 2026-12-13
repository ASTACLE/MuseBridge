package gateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/token"
)

// firstWriteHook fires fn once, right after the first body chunk has
// been written to the client — i.e. mid-transfer, after the download
// handler's pre-flight checks have already passed.
type firstWriteHook struct {
	*httptest.ResponseRecorder
	fn    func()
	fired bool
}

func (h *firstWriteHook) Write(p []byte) (int, error) {
	n, err := h.ResponseRecorder.Write(p)
	if !h.fired {
		h.fired = true
		h.fn()
	}
	return n, err
}

// Review round 5, medium: the download permission/status check must
// hold for the whole transfer, not just its first byte. Revoking the
// file-transfer switch (or the job reaching a terminal state) while a
// paced download is in flight truncates the transfer at the next
// chunk and is audited; a normal download is unaffected.
func TestMeshDownloadInterruptedMidTransfer(t *testing.T) {
	content := strings.Repeat("x", 200<<10) // several 32 KiB chunks

	setup := func(t *testing.T) (s *Server, aID, bID, bPlain, jobID string) {
		t.Helper()
		var aPlain string
		s, aID, aPlain, bID, bPlain = meshServer(t)
		_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
		_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})
		jobID = meshUpload(t, s, aPlain, bID, "big.bin", content)
		meshCall(t, s.requireAuth(s.meshClaimHandler), http.MethodPost,
			"/api/v1/node/jobs/claim", bPlain, `{}`)
		if j, _ := s.meshGet(jobID); j.Status != meshRunning {
			t.Fatalf("job not running after claim: %s", j.Status)
		}
		return s, aID, bID, bPlain, jobID
	}
	download := func(s *Server, bPlain, jobID string, hook func()) *firstWriteHook {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/mesh/files/"+jobID, nil)
		req.Header.Set("Authorization", "Bearer "+bPlain)
		req.SetPathValue("id", jobID)
		w := &firstWriteHook{ResponseRecorder: httptest.NewRecorder(), fn: hook}
		s.requireAuth(s.meshDownloadHandler)(w, req)
		return w
	}
	auditInterrupted := func(t *testing.T, s *Server) {
		t.Helper()
		entries, err := s.audit.Tail(1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Op == "mesh_file" && strings.Contains(e.Result, "interrupted") {
				return
			}
		}
		t.Fatal("mid-transfer interruption not audited")
	}

	t.Run("switch off mid-download", func(t *testing.T) {
		s, _, bID, bPlain, jobID := setup(t)
		w := download(s, bPlain, jobID, func() {
			_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: false})
		})
		if got := w.Body.Len(); got == 0 || got >= len(content) {
			t.Fatalf("transfer not truncated: got %d of %d bytes", got, len(content))
		}
		auditInterrupted(t, s)
	})

	t.Run("sender switch off mid-download", func(t *testing.T) {
		s, aID, _, bPlain, jobID := setup(t)
		w := download(s, bPlain, jobID, func() {
			_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: false})
		})
		if got := w.Body.Len(); got == 0 || got >= len(content) {
			t.Fatalf("transfer not truncated: got %d of %d bytes", got, len(content))
		}
		auditInterrupted(t, s)
	})

	t.Run("job terminal mid-download", func(t *testing.T) {
		s, _, _, bPlain, jobID := setup(t)
		w := download(s, bPlain, jobID, func() {
			rec := meshCall(t, s.requireAuth(s.meshResultHandler), http.MethodPost,
				"/api/v1/node/jobs/"+jobID+"/result", bPlain, `{"ok":true}`)
			if rec.Code != http.StatusOK {
				t.Errorf("result mid-download: %d %s", rec.Code, rec.Body.String())
			}
		})
		if got := w.Body.Len(); got == 0 || got >= len(content) {
			t.Fatalf("transfer not truncated: got %d of %d bytes", got, len(content))
		}
		auditInterrupted(t, s)
	})

	t.Run("normal download unaffected", func(t *testing.T) {
		s, _, _, bPlain, jobID := setup(t)
		w := download(s, bPlain, jobID, func() {})
		if w.Code != http.StatusOK || w.Body.String() != content {
			t.Fatalf("normal download: code=%d bytes=%d want %d",
				w.Code, w.Body.Len(), len(content))
		}
	})
}

// Review round 5, untested path: an approval decision whose persist
// fails must roll back to pending_approval and answer 500, so the
// user can retry — never report a decision MB would forget on
// restart. Fault injection: the jobs file path is replaced by a
// directory, so the atomic rename in persistLocked fails.
func TestMeshDecisionPersistFailureRollsBack(t *testing.T) {
	s, _, aPlain, bID, _ := meshServer(t)
	_ = s.tokens.SetMesh(bID, token.MeshPerms{CrossExec: true})
	job := meshSubmitJob(t, s, aPlain,
		`{"to":"`+bID+`","kind":"exec","command":"echo hi"}`)
	if job.Status != meshPendingApproval {
		t.Fatalf("want pending_approval got %s", job.Status)
	}

	path := filepath.Join(s.cfg.DataDir, "mesh-jobs.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	decide := func(approve bool) *httptest.ResponseRecorder {
		verb := "reject"
		if approve {
			verb = "approve"
		}
		return meshCall(t, s.localMeshDecideHandler(approve), http.MethodPost,
			"/local/v1/mesh/jobs/"+job.ID+"/"+verb, "", `{}`)
	}
	for _, approve := range []bool{true, false} {
		if rec := decide(approve); rec.Code != http.StatusInternalServerError {
			t.Fatalf("decide approve=%v with persist failing: want 500 got %d %s",
				approve, rec.Code, rec.Body.String())
		}
		if j, _ := s.meshGet(job.ID); j.Status != meshPendingApproval {
			t.Fatalf("decide approve=%v not rolled back: status=%s", approve, j.Status)
		}
	}

	// Fault cleared: the same decision now lands and persists.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if rec := decide(true); rec.Code != http.StatusOK {
		t.Fatalf("approve after fault cleared: %d %s", rec.Code, rec.Body.String())
	}
	if j, _ := s.meshGet(job.ID); j.Status != meshPending {
		t.Fatalf("after approve: status=%s want pending", j.Status)
	}
	s2 := meshRestart(s)
	if j, ok := s2.meshGet(job.ID); !ok || j.Status != meshPending {
		t.Fatalf("after restart: ok=%v status=%s want pending", ok, j.Status)
	}
}

// Review round 5, untested path: download refused when the SENDER's
// file-transfer switch is off (the receiver-side case was already
// covered), with an audit entry.
func TestMeshDownloadSenderSwitchOffRefused(t *testing.T) {
	s, aID, aPlain, bID, bPlain := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})
	jobID := meshUpload(t, s, aPlain, bID, "a.txt", "alpha")
	meshCall(t, s.requireAuth(s.meshClaimHandler), http.MethodPost,
		"/api/v1/node/jobs/claim", bPlain, `{}`)

	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: false})
	rec := meshCall(t, s.requireAuth(s.meshDownloadHandler), http.MethodGet,
		"/api/v1/mesh/files/"+jobID, bPlain, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("download with sender switch off: want 403 got %d %s",
			rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "alpha") {
		t.Fatal("file bytes leaked despite sender switch off")
	}
	entries, err := s.audit.Tail(1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Op == "mesh_file" && strings.Contains(e.Result, "refused:") &&
			strings.Contains(e.Detail, "download") {
			return
		}
	}
	t.Fatal("sender-switch-off download refusal not audited")
}
