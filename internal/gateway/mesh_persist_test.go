package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// meshRestart builds a fresh Server over the same data dir, simulating
// an MB restart: new mesh store, same tokens/audit on disk.
func meshRestart(s *Server) *Server {
	return &Server{
		cfg: s.cfg, tokens: s.tokens, act: s.act, audit: s.audit,
		roots: s.roots, pair: newPairStore(),
	}
}

func meshSubmitJob(t *testing.T, s *Server, plain, body string) meshJob {
	t.Helper()
	rec := meshCall(t, s.requireAuth(s.meshNodeSubmitHandler), http.MethodPost,
		"/api/v1/mesh/submit", plain, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("submit: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Job meshJob `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Job
}

func meshUpload(t *testing.T, s *Server, plain, toID, name, content string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	target := "/api/v1/mesh/send-file?to=" + toID + "&name=" + name +
		"&sha256=" + hex.EncodeToString(sum[:])
	rec := meshCall(t, s.requireAuth(s.meshSendFileHandler), http.MethodPost, target, plain, content)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var sent struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	return sent.JobID
}

// MB restart must not lose queued matrix jobs: pending, pending
// approval and file jobs (with spool) survive; a job that was running
// when MB died goes back to pending so the node can claim it again.
func TestMeshJobsSurviveRestart(t *testing.T) {
	s, aID, aPlain, bID, bPlain := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true, CrossExec: true})

	task := meshSubmitJob(t, s, aPlain, `{"to":"`+bID+`","kind":"task","title":"hi"}`)
	execJob := meshSubmitJob(t, s, aPlain, `{"to":"`+bID+`","kind":"exec","command":"echo hi"}`)
	fileJob := meshUpload(t, s, aPlain, bID, "hello.txt", "hello mesh")

	// B claims the task (running), then MB "restarts".
	rec := meshCall(t, s.requireAuth(s.meshClaimHandler), http.MethodPost,
		"/api/v1/node/jobs/claim", bPlain, `{}`)
	if !strings.Contains(rec.Body.String(), task.ID) {
		t.Fatalf("claim before restart: %s", rec.Body.String())
	}

	s2 := meshRestart(s)
	jobs := map[string]meshJob{}
	for _, j := range s2.meshList() {
		jobs[j.ID] = j
	}
	if len(jobs) != 3 {
		t.Fatalf("want 3 jobs after restart, got %d: %+v", len(jobs), jobs)
	}
	if jobs[task.ID].Status != meshPending {
		t.Fatalf("running job after restart: want pending got %s", jobs[task.ID].Status)
	}
	if jobs[execJob.ID].Status != meshPendingApproval {
		t.Fatalf("pending_approval after restart: got %s", jobs[execJob.ID].Status)
	}
	if jobs[fileJob].Status != meshPending {
		t.Fatalf("file job after restart: got %s", jobs[fileJob].Status)
	}
	// The requeued task and the file job are claimable again;
	// download requires the claimed (running) state.
	rec = meshCall(t, s2.requireAuth(s2.meshClaimHandler), http.MethodPost,
		"/api/v1/node/jobs/claim", bPlain, `{}`)
	if !strings.Contains(rec.Body.String(), task.ID) || !strings.Contains(rec.Body.String(), fileJob) {
		t.Fatalf("requeued jobs not claimable after restart: %s", rec.Body.String())
	}
	// Spool file survived and is downloadable by the receiver.
	rec = meshCall(t, s2.requireAuth(s2.meshDownloadHandler), http.MethodGet,
		"/api/v1/mesh/files/"+fileJob, bPlain, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "hello mesh" {
		t.Fatalf("download after restart: %d %q", rec.Code, rec.Body.String())
	}
}

// Spool files with no live job record are orphans and are removed at
// startup; spool files backing a live file job are kept. A file job
// whose spool vanished is marked failed, never left claimable.
func TestMeshOrphanSpoolCleanupOnRestart(t *testing.T) {
	s, aID, aPlain, bID, bPlain := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})
	kept := meshUpload(t, s, aPlain, bID, "kept.txt", "keep me")
	lost := meshUpload(t, s, aPlain, bID, "lost.txt", "lose me")

	spool := filepath.Join(s.cfg.DataDir, "mesh-spool")
	for _, name := range []string{"mesh_deadbeefdeadbeef", "upload-123456"} {
		if err := os.WriteFile(filepath.Join(spool, name), []byte("orphan"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(spool, lost)); err != nil {
		t.Fatal(err)
	}

	s2 := meshRestart(s)
	_ = s2.meshList() // trigger load + cleanup
	for _, name := range []string{"mesh_deadbeefdeadbeef", "upload-123456"} {
		if _, err := os.Stat(filepath.Join(spool, name)); !os.IsNotExist(err) {
			t.Fatalf("orphan %s not removed (err=%v)", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(spool, kept)); err != nil {
		t.Fatalf("live spool file removed: %v", err)
	}
	j, ok := s2.meshGet(lost)
	if !ok || j.Status != meshFailed || j.Error == "" {
		t.Fatalf("lost-spool job: ok=%v status=%s error=%q", ok, j.Status, j.Error)
	}
	rec := meshCall(t, s2.requireAuth(s2.meshClaimHandler), http.MethodPost,
		"/api/v1/node/jobs/claim", bPlain, `{}`)
	if strings.Contains(rec.Body.String(), lost) {
		t.Fatalf("lost-spool job still claimable: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), kept) {
		t.Fatalf("kept file job not claimable: %s", rec.Body.String())
	}
}

// A corrupt jobs file degrades to an empty queue with the bad file
// quarantined for inspection; the gateway keeps working.
func TestMeshCorruptJobsFileDegrades(t *testing.T) {
	s, _, aPlain, bID, _ := meshServer(t)
	path := filepath.Join(s.cfg.DataDir, "mesh-jobs.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	job := meshSubmitJob(t, s, aPlain, `{"to":"`+bID+`","kind":"task","title":"after corrupt"}`)
	if job.Status != meshPending {
		t.Fatalf("job after corrupt load: %s", job.Status)
	}
	entries, err := os.ReadDir(s.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	quarantined := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "mesh-jobs.json.corrupt-") {
			quarantined = true
		}
	}
	if !quarantined {
		t.Fatalf("corrupt file not quarantined: %v", entries)
	}
	// And the new queue is durable again.
	s2 := meshRestart(s)
	if _, ok := s2.meshGet(job.ID); !ok {
		t.Fatal("job created after corrupt load did not survive restart")
	}
}

// Relay limits: per-node concurrent transfers are capped; the excess
// upload is refused 429 with Retry-After and an audit entry, before
// spooling bytes.
func TestMeshUploadConcurrencyLimit(t *testing.T) {
	t.Setenv("MUSEBRIDGE_MESH_MAX_TRANSFERS_PER_NODE", "1")
	s, aID, aPlain, bID, _ := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})

	content := "slow upload body"
	sum := sha256.Sum256([]byte(content))
	target := "/api/v1/mesh/send-file?to=" + bID + "&name=slow.txt&sha256=" +
		hex.EncodeToString(sum[:])

	pr, pw := io.Pipe()
	req := httptest.NewRequest(http.MethodPost, target, pr)
	req.Header.Set("Authorization", "Bearer "+aPlain)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.requireAuth(s.meshSendFileHandler)(rec, req)
	}()
	// Wait until the first upload holds its slot (spool temp exists).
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
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second concurrent upload: want 429 got %d %s", second.Code, second.Body.String())
	}
	if second.Header().Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}

	if _, err := pw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	<-done
	if rec.Code != http.StatusOK {
		t.Fatalf("first upload: %d %s", rec.Code, rec.Body.String())
	}
	entries, err := s.audit.Tail(1000)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if e.Op == "mesh_file" && strings.Contains(e.Result, "concurrency") {
			found = true
		}
	}
	if !found {
		t.Fatal("concurrency refusal not audited")
	}
}

// Relay limits: single-file cap and spool quota are configurable and
// refuse with 413 / 507 plus audit entries.
func TestMeshUploadSizeAndQuotaLimits(t *testing.T) {
	t.Setenv("MUSEBRIDGE_MESH_MAX_FILE_BYTES", "4")
	s, aID, aPlain, bID, _ := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})

	content := "0123456789"
	sum := sha256.Sum256([]byte(content))
	target := "/api/v1/mesh/send-file?to=" + bID + "&name=big.txt&sha256=" +
		hex.EncodeToString(sum[:])
	rec := meshCall(t, s.requireAuth(s.meshSendFileHandler), http.MethodPost, target, aPlain, content)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize upload: want 413 got %d %s", rec.Code, rec.Body.String())
	}

	// Quota: a restarted store re-reads limits from the environment.
	// Quota 4 bytes admits one 3-byte file, then refuses the next.
	t.Setenv("MUSEBRIDGE_MESH_MAX_FILE_BYTES", "1048576")
	t.Setenv("MUSEBRIDGE_MESH_SPOOL_QUOTA_BYTES", "4")
	s2 := meshRestart(s)
	_ = s2.meshList()
	small := "abc"
	sum = sha256.Sum256([]byte(small))
	target = "/api/v1/mesh/send-file?to=" + bID + "&name=small.txt&sha256=" +
		hex.EncodeToString(sum[:])
	rec = meshCall(t, s2.requireAuth(s2.meshSendFileHandler), http.MethodPost, target, aPlain, small)
	if rec.Code != http.StatusOK {
		t.Fatalf("small upload under quota: %d %s", rec.Code, rec.Body.String())
	}
	rec = meshCall(t, s2.requireAuth(s2.meshSendFileHandler), http.MethodPost, target, aPlain, small)
	if rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("upload over spool quota: want 507 got %d %s", rec.Code, rec.Body.String())
	}
}

// Relay pacing: a configured per-transfer byte rate actually slows
// the upload instead of letting it saturate the channel.
func TestMeshUploadRatePacing(t *testing.T) {
	t.Setenv("MUSEBRIDGE_MESH_TRANSFER_RATE_BPS", "16384")
	s, aID, aPlain, bID, _ := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})
	content := strings.Repeat("x", 16384)
	start := time.Now()
	meshUpload(t, s, aPlain, bID, "paced.txt", content)
	if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
		t.Fatalf("upload not paced: 16KiB at 16KiB/s took %v", elapsed)
	}
}

// Global cap binds across nodes even when each node is under its own
// per-node cap; releasing a slot frees it for the next transfer.
func TestTransferLimiterGlobalCap(t *testing.T) {
	limits := meshLimits{perNode: 2, global: 2}
	l := newTransferLimiter()
	r1, ok1 := l.acquire("a", limits)
	_, ok2 := l.acquire("b", limits)
	_, ok3 := l.acquire("c", limits)
	if !ok1 || !ok2 || ok3 {
		t.Fatalf("global cap: ok=%v,%v,%v want true,true,false", ok1, ok2, ok3)
	}
	r1()
	if _, ok := l.acquire("c", limits); !ok {
		t.Fatal("released slot not reusable")
	}
	// Per-node cap binds even with global room.
	l2 := newTransferLimiter()
	limits.global = 10
	if _, ok := l2.acquire("a", limits); !ok {
		t.Fatal("first acquire refused")
	}
	if _, ok := l2.acquire("a", limits); !ok {
		t.Fatal("second acquire refused")
	}
	if _, ok := l2.acquire("a", limits); ok {
		t.Fatal("per-node cap not enforced")
	}
	if _, ok := l2.acquire("b", limits); !ok {
		t.Fatal("other node blocked by per-node cap")
	}
}

// Invalid limit env values fall back to defaults instead of breaking
// the relay or silently disabling a cap.
func TestMeshLimitsEnvFallback(t *testing.T) {
	t.Setenv("MUSEBRIDGE_MESH_MAX_FILE_BYTES", "banana")
	t.Setenv("MUSEBRIDGE_MESH_MAX_TRANSFERS_PER_NODE", "0")
	t.Setenv("MUSEBRIDGE_MESH_TRANSFER_RATE_BPS", "0")
	limits := meshLimitsFromEnv()
	if limits.maxFileBytes != defaultMeshMaxFileBytes {
		t.Fatalf("invalid max file: got %d", limits.maxFileBytes)
	}
	if limits.perNode != defaultMeshPerNode {
		t.Fatalf("zero per-node: got %d", limits.perNode)
	}
	if limits.rateBytesPerSec != 0 {
		t.Fatalf("explicit zero rate must disable pacing, got %d", limits.rateBytesPerSec)
	}
}

// Downloads share the concurrency cap: a second download by the same
// receiver while one is in flight is refused 429 + Retry-After.
func TestMeshDownloadConcurrencyLimit(t *testing.T) {
	t.Setenv("MUSEBRIDGE_MESH_MAX_TRANSFERS_PER_NODE", "1")
	t.Setenv("MUSEBRIDGE_MESH_TRANSFER_RATE_BPS", "65536")
	s, aID, aPlain, bID, bPlain := meshServer(t)
	_ = s.tokens.SetMesh(aID, token.MeshPerms{FileTransfer: true})
	_ = s.tokens.SetMesh(bID, token.MeshPerms{FileTransfer: true})
	jobID := meshUpload(t, s, aPlain, bID, "big.bin", strings.Repeat("y", 65536))
	// Claim first: download requires a running job.
	meshCall(t, s.requireAuth(s.meshClaimHandler), http.MethodPost,
		"/api/v1/node/jobs/claim", bPlain, `{}`)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- meshCall(t, s.requireAuth(s.meshDownloadHandler), http.MethodGet,
			"/api/v1/mesh/files/"+jobID, bPlain, "")
	}()
	time.Sleep(250 * time.Millisecond)
	second := meshCall(t, s.requireAuth(s.meshDownloadHandler), http.MethodGet,
		"/api/v1/mesh/files/"+jobID, bPlain, "")
	if second.Code != http.StatusTooManyRequests || second.Header().Get("Retry-After") == "" {
		t.Fatalf("second concurrent download: want 429+Retry-After got %d", second.Code)
	}
	first := <-done
	if first.Code != http.StatusOK || first.Body.Len() != 65536 {
		t.Fatalf("first download: %d len=%d", first.Code, first.Body.Len())
	}
}
