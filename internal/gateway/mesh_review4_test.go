package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/token"
)

// Review round 4, high 1: approval decisions must persist. Approve,
// reject and the permission-off auto-reject all survive an MB restart
// in their decided state — never back to pending_approval.
func TestMeshDecisionPersistsAcrossRestart(t *testing.T) {
	s, _, aPlain, bID, bPlain := meshServer(t)
	_ = bPlain
	_ = s.tokens.SetMesh(bID, token.MeshPerms{CrossExec: true})
	submit := func(cmd string) meshJob {
		return meshSubmitJob(t, s, aPlain, `{"to":"`+bID+`","kind":"exec","command":"`+cmd+`"}`)
	}
	approved := submit("echo one")
	rejected := submit("echo two")
	permOff := submit("echo three")
	for _, j := range []meshJob{approved, rejected, permOff} {
		if j.Status != meshPendingApproval {
			t.Fatalf("exec job not pending approval: %s", j.Status)
		}
	}
	decide := func(id string, approve bool) *httptest.ResponseRecorder {
		verb := "reject"
		if approve {
			verb = "approve"
		}
		return meshCall(t, s.localMeshDecideHandler(approve), http.MethodPost,
			"/local/v1/mesh/jobs/"+id+"/"+verb, "", `{}`)
	}
	if rec := decide(approved.ID, true); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	if rec := decide(rejected.ID, false); rec.Code != http.StatusOK {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body.String())
	}
	// Permission switched off before approval: auto-reject.
	_ = s.tokens.SetMesh(bID, token.MeshPerms{CrossExec: false})
	if rec := decide(permOff.ID, true); rec.Code != http.StatusForbidden {
		t.Fatalf("approve with permission off: want 403 got %d %s", rec.Code, rec.Body.String())
	}

	s2 := meshRestart(s)
	want := map[string]string{
		approved.ID: meshPending,
		rejected.ID: meshRejected,
		permOff.ID:  meshRejected,
	}
	for id, status := range want {
		j, ok := s2.meshGet(id)
		if !ok || j.Status != status {
			t.Fatalf("after restart job %s: ok=%v status=%s want %s", id, ok, j.Status, status)
		}
	}
}

// Review round 4, high 2: download re-checks permission switches and
// job status. Pending (unclaimed), done, failed and rejected jobs
// serve no bytes; switching file transfer off after claim stops the
// download; rejected/failed file jobs drop their spool copy.
func TestMeshDownloadRechecksPermsAndStatus(t *testing.T) {
	s, aID, aPlain, bID, bPlain := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})
	dl := s.requireAuth(s.meshDownloadHandler)
	claim := func() {
		meshCall(t, s.requireAuth(s.meshClaimHandler), http.MethodPost,
			"/api/v1/node/jobs/claim", bPlain, `{}`)
	}
	download := func(id string) *httptest.ResponseRecorder {
		return meshCall(t, dl, http.MethodGet, "/api/v1/mesh/files/"+id, bPlain, "")
	}
	spoolPath := func(id string) string {
		return filepath.Join(s.cfg.DataDir, "mesh-spool", id)
	}
	result := func(id string, ok bool) {
		body := `{"ok":true}`
		if !ok {
			body = `{"ok":false,"error":"boom"}`
		}
		rec := meshCall(t, s.requireAuth(s.meshResultHandler), http.MethodPost,
			"/api/v1/node/jobs/"+id+"/result", bPlain, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("result %s: %d %s", id, rec.Code, rec.Body.String())
		}
	}

	jobID := meshUpload(t, s, aPlain, bID, "a.txt", "alpha")
	if rec := download(jobID); rec.Code != http.StatusConflict {
		t.Fatalf("download pending job: want 409 got %d", rec.Code)
	}
	claim()
	if rec := download(jobID); rec.Code != http.StatusOK || rec.Body.String() != "alpha" {
		t.Fatalf("download running job: %d %q", rec.Code, rec.Body.String())
	}
	// Switch off after claim: bytes stop.
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: false})
	if rec := download(jobID); rec.Code != http.StatusForbidden {
		t.Fatalf("download with switch off: want 403 got %d", rec.Code)
	}
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})
	result(jobID, true)
	if rec := download(jobID); rec.Code != http.StatusConflict {
		t.Fatalf("download done job: want 409 got %d", rec.Code)
	}
	if _, err := os.Stat(spoolPath(jobID)); !os.IsNotExist(err) {
		t.Fatalf("done job spool not removed (err=%v)", err)
	}

	// Failed delivery: spool dropped, no re-download.
	failedID := meshUpload(t, s, aPlain, bID, "b.txt", "bravo")
	claim()
	result(failedID, false)
	if rec := download(failedID); rec.Code != http.StatusConflict {
		t.Fatalf("download failed job: want 409 got %d", rec.Code)
	}
	if _, err := os.Stat(spoolPath(failedID)); !os.IsNotExist(err) {
		t.Fatalf("failed job spool not removed (err=%v)", err)
	}

	// Rejected at claim (sender switch off): spool dropped at once.
	rejectedID := meshUpload(t, s, aPlain, bID, "c.txt", "charlie")
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: false})
	claim()
	if j, _ := s.meshGet(rejectedID); j.Status != meshRejected {
		t.Fatalf("job rejected at claim: status=%s", j.Status)
	}
	if _, err := os.Stat(spoolPath(rejectedID)); !os.IsNotExist(err) {
		t.Fatalf("rejected job spool not removed (err=%v)", err)
	}
	if rec := download(rejectedID); rec.Code != http.StatusConflict {
		t.Fatalf("download rejected job: want 409 got %d", rec.Code)
	}

	// Refusals are audited.
	entries, err := s.audit.Tail(1000)
	if err != nil {
		t.Fatal(err)
	}
	refused := 0
	for _, e := range entries {
		if e.Op == "mesh_file" && strings.Contains(e.Result, "refused:") &&
			strings.Contains(e.Detail, "download") {
			refused++
		}
	}
	if refused < 4 {
		t.Fatalf("download refusals audited: got %d want >=4", refused)
	}
}

// Review round 4, medium 4: concurrent uploads reserve quota, so two
// uploads that each fit alone cannot jointly overshoot. The second
// is refused 507 before its body is read; after the first lands, the
// remaining quota is exact.
func TestMeshUploadQuotaReservationConcurrent(t *testing.T) {
	t.Setenv("MUSEBRIDGE_MESH_SPOOL_QUOTA_BYTES", "100")
	s, aID, aPlain, bID, _ := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})

	content := strings.Repeat("x", 60)
	sum := sha256.Sum256([]byte(content))
	target := "/api/v1/mesh/send-file?to=" + bID + "&name=big.bin&sha256=" +
		hex.EncodeToString(sum[:])

	pr, pw := io.Pipe()
	req := httptest.NewRequest(http.MethodPost, target, pr)
	req.ContentLength = 60 // declared length drives the reservation
	req.Header.Set("Authorization", "Bearer "+aPlain)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.requireAuth(s.meshSendFileHandler)(rec, req)
	}()
	// Wait until the first upload holds its reservation (spool temp).
	spool := filepath.Join(s.cfg.DataDir, "mesh-spool")
	deadline := time.Now().Add(5 * time.Second)
	for {
		entries, _ := os.ReadDir(spool)
		if len(entries) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first upload never reached spool")
		}
		time.Sleep(10 * time.Millisecond)
	}

	second := meshCall(t, s.requireAuth(s.meshSendFileHandler), http.MethodPost,
		target, aPlain, content)
	if second.Code != http.StatusInsufficientStorage {
		t.Fatalf("concurrent upload over reserved quota: want 507 got %d %s",
			second.Code, second.Body.String())
	}

	if _, err := pw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	<-done
	if rec.Code != http.StatusOK {
		t.Fatalf("first upload: %d %s", rec.Code, rec.Body.String())
	}
	// 60 of 100 used: 40 fits exactly, 1 more does not.
	meshUpload(t, s, aPlain, bID, "fit.bin", strings.Repeat("y", 40))
	one := "z"
	sum = sha256.Sum256([]byte(one))
	over := "/api/v1/mesh/send-file?to=" + bID + "&name=over.bin&sha256=" +
		hex.EncodeToString(sum[:])
	rec2 := meshCall(t, s.requireAuth(s.meshSendFileHandler), http.MethodPost,
		over, aPlain, one)
	if rec2.Code != http.StatusInsufficientStorage {
		t.Fatalf("upload past full quota: want 507 got %d", rec2.Code)
	}
}

// Review round 4, low: jobs file with an unknown format version is
// quarantined like corruption; duplicate job IDs keep the first
// record instead of silently overwriting.
func TestMeshJobsFileVersionAndDuplicateIDs(t *testing.T) {
	s, _, _, _, _ := meshServer(t)
	path := filepath.Join(s.cfg.DataDir, "mesh-jobs.json")
	if err := os.WriteFile(path, []byte(
		`{"version":2,"jobs":[{"id":"mesh_aaa","kind":"task","status":"pending"}]}`),
		0o600); err != nil {
		t.Fatal(err)
	}
	if jobs := s.meshList(); len(jobs) != 0 {
		t.Fatalf("unknown-version jobs file loaded: %+v", jobs)
	}
	entries, _ := os.ReadDir(s.cfg.DataDir)
	quarantined := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "mesh-jobs.json.corrupt-") {
			quarantined = true
		}
	}
	if !quarantined {
		t.Fatal("unknown-version jobs file not quarantined")
	}

	s2 := meshRestart(s)
	now := time.Now().UTC().Format(time.RFC3339)
	dup := fmt.Sprintf(`{"version":1,"jobs":[`+
		`{"id":"mesh_dup","kind":"task","title":"first","status":"pending","created_at":%q,"updated_at":%q},`+
		`{"id":"mesh_dup","kind":"task","title":"second","status":"pending","created_at":%q,"updated_at":%q}]}`,
		now, now, now, now)
	if err := os.WriteFile(path, []byte(dup), 0o600); err != nil {
		t.Fatal(err)
	}
	jobs := s2.meshList()
	if len(jobs) != 1 || jobs[0].Title != "first" {
		t.Fatalf("duplicate IDs: got %+v want single first record", jobs)
	}
}
