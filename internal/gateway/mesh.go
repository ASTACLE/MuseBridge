package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/policy"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// MuseMesh hub (steps 4-7): MuseBridge is the mailbox between nodes.
// Nodes only ever dial out to MB (EasyTier no-tun cannot accept), so
// cross-node work is a job queue the target node claims by polling:
//
//	file          A uploads to MB spool -> B claims, downloads, verifies
//	folder_*      user browses/writes B's authorized share dir via job
//	task          A delivers a task description to B's inbox (default)
//	exec          A asks B to run a command (experimental, per-node
//	              default off, user approval or whitelist, full audit)
//
// Every creation, approval, refusal and completion writes an audit
// entry. Permission switches live on the token record (token.MeshPerms)
// and are enforced here, never trusted from the node or the UI.

const (
	meshKindFile         = "file"
	meshKindFolderList   = "folder_list"
	meshKindFolderRead   = "folder_read"
	meshKindFolderWrite  = "folder_write"
	meshKindFolderDelete = "folder_delete"
	meshKindTask         = "task"
	meshKindExec         = "exec"
)

const (
	meshPendingApproval = "pending_approval"
	meshPending         = "pending"
	meshRunning         = "running"
	meshDone            = "done"
	meshFailed          = "failed"
	meshRejected        = "rejected"
)

// meshJobRetention bounds how long finished jobs stay in the queue
// (and on disk) for status polling and the audit view.
const meshJobRetention = 7 * 24 * time.Hour

type meshJob struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	FromID    string    `json:"from_id"`
	FromName  string    `json:"from_name"`
	ToID      string    `json:"to_id"`
	ToName    string    `json:"to_name"`
	Status    string    `json:"status"`
	Path      string    `json:"path,omitempty"`
	Content   string    `json:"content,omitempty"`
	Command   string    `json:"command,omitempty"`
	Title     string    `json:"title,omitempty"`
	Body      string    `json:"body,omitempty"`
	FileName  string    `json:"file_name,omitempty"`
	FileSize  int64     `json:"file_size,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	Result    string    `json:"result,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Approval binding (item 6): hash of the payload the user saw;
	// re-verified at claim so a mutated job cannot ride an approval.
	PayloadHash  string     `json:"payload_hash,omitempty"`
	RejectReason string     `json:"reject_reason,omitempty"`
	ApprovalExp  *time.Time `json:"approval_expires_at,omitempty"`
}

type meshStore struct {
	mu        sync.Mutex
	jobs      map[string]*meshJob
	path      string // mesh-jobs.json; empty = in-memory only (tests)
	limits    meshLimits
	transfers *transferLimiter
	// spoolReserved is bytes promised to in-flight uploads. Quota
	// checks count spool-on-disk + reserved, so concurrent uploads
	// cannot each pass against the same free space and jointly
	// overshoot the quota. Guarded by mu.
	spoolReserved int64
}

// cloneMeshJob deep-copies a job (ApprovalExp pointer
// included). The store owns its jobs: claim/result/decide
// mutate them under store.mu, so any copy leaving the store —
// or entering it — must be made under that lock and share no
// reference with the stored record. meshCreate used to copy
// the job AFTER unlocking, racing a claim that landed in
// between, and returned a struct sharing ApprovalExp with the
// stored job.
func cloneMeshJob(j *meshJob) *meshJob {
	if j == nil {
		return nil
	}
	out := *j
	if j.ApprovalExp != nil {
		exp := *j.ApprovalExp
		out.ApprovalExp = &exp
	}
	return &out
}

func (s *Server) ensureMesh() *meshStore {
	s.meshOnce.Do(func() {
		if s.mesh == nil {
			// Restores persisted jobs and reconciles the spool:
			// live file jobs keep their spool copy, orphans go.
			s.mesh = s.loadMeshStore()
		}
	})
	return s.mesh
}

// meshJobStillAllowed re-checks current switches and account status
// at claim/approve time: turning a switch off or disabling an account
// must kill already-queued work, not just new submissions.
func (s *Server) meshJobStillAllowed(j *meshJob) bool {
	to, err := s.tokens.Get(j.ToID)
	if err != nil || to.Status != token.StatusActive {
		return false
	}
	switch j.Kind {
	case meshKindFile:
		if j.FromID == "local" {
			// User-initiated from the local console (e.g.
			// reviewer provision): no sender account exists,
			// only the receiver's switch gates delivery.
			return to.Mesh.CanFileTransfer()
		}
		from, err := s.tokens.Get(j.FromID)
		return err == nil && from.Status == token.StatusActive && from.Mesh.CanFileTransfer() && to.Mesh.CanFileTransfer()
	case meshKindFolderList, meshKindFolderRead:
		return to.Mesh.CanFolderRead()
	case meshKindFolderWrite:
		return to.Mesh.CanFolderWrite()
	case meshKindFolderDelete:
		return to.Mesh.CanFolderDelete()
	case meshKindExec:
		return to.Mesh.CanCrossExec()
	default:
		return true
	}
}

func newMeshJobID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "mesh_" + hex.EncodeToString(b[:])
}

func (s *Server) meshSpoolDir() string {
	return filepath.Join(s.cfg.DataDir, "mesh-spool")
}

// meshCreate validates permissions and enqueues a job. from is nil for
// user-initiated jobs from the local console.
func (s *Server) meshCreate(from *token.Token, to *token.Token, job *meshJob) (*meshJob, int, string) {
	if to.EffectiveRole() == token.RoleReviewer {
		return nil, http.StatusForbidden, "reviewer identity is not a mesh node"
	}
	if to.Status != token.StatusActive {
		return nil, http.StatusForbidden, "target account is disabled"
	}
	fromID, fromName := "local", "小文"
	if from != nil {
		fromID, fromName = from.ID, from.Name
	}
	// A node can never approve or target itself into privilege: self
	// jobs are refused outright (no批自己, no loopback laundering).
	if from != nil && from.ID == to.ID {
		return nil, http.StatusForbidden, "a node cannot send mesh jobs to itself"
	}
	switch job.Kind {
	case meshKindFile:
		// from == nil is the local user (console/provision):
		// only the receiver's file switch gates it. A node
		// sender needs its own switch too.
		if !to.Mesh.CanFileTransfer() || (from != nil && !from.Mesh.CanFileTransfer()) {
			return nil, http.StatusForbidden, "file transfer switch is off for sender or receiver"
		}
	case meshKindFolderList, meshKindFolderRead:
		if !to.Mesh.CanFolderRead() {
			return nil, http.StatusForbidden, "remote folder switch is off for this node"
		}
	case meshKindFolderWrite:
		if !to.Mesh.CanFolderWrite() {
			return nil, http.StatusForbidden, "folder write is not authorized for this node"
		}
	case meshKindFolderDelete:
		if !to.Mesh.CanFolderDelete() {
			return nil, http.StatusForbidden, "folder delete is not authorized for this node"
		}
	case meshKindTask:
		// Task descriptions are the default cross-node channel; the
		// receiving Muse decides what to do with it.
	case meshKindExec:
		if !to.Mesh.CanCrossExec() {
			return nil, http.StatusForbidden, "cross-node execution is off for this node (experimental, default off)"
		}
	default:
		return nil, http.StatusBadRequest, "unknown mesh job kind"
	}
	job.ID = newMeshJobID()
	job.FromID, job.FromName = fromID, fromName
	job.ToID, job.ToName = to.ID, to.Name
	job.CreatedAt, job.UpdatedAt = time.Now(), time.Now()
	job.PayloadHash = meshPayloadHash(job)
	if job.Kind == meshKindExec && !to.Mesh.Whitelisted(job.Command) {
		job.Status = meshPendingApproval
		exp := time.Now().Add(30 * time.Minute)
		job.ApprovalExp = &exp
	} else {
		job.Status = meshPending
	}
	store := s.ensureMesh()
	store.mu.Lock()
	pending := 0
	for _, j := range store.jobs {
		if j.ToID == to.ID && (j.Status == meshPending || j.Status == meshPendingApproval || j.Status == meshRunning) {
			pending++
		}
	}
	if pending >= 100 {
		store.mu.Unlock()
		return nil, http.StatusTooManyRequests, "target node already has 100 queued mesh jobs"
	}
	// Prune finished jobs beyond a retention window so the map and
	// the audit view stay bounded.
	cutoff := time.Now().Add(-meshJobRetention)
	for id, j := range store.jobs {
		if j.UpdatedAt.Before(cutoff) && j.Status != meshPending && j.Status != meshPendingApproval && j.Status != meshRunning {
			delete(store.jobs, id)
		}
	}
	stored := cloneMeshJob(job)
	store.jobs[stored.ID] = stored
	if err := store.persistLocked(); err != nil {
		delete(store.jobs, stored.ID)
		store.mu.Unlock()
		return nil, http.StatusInternalServerError, "persist mesh job failed: " + err.Error()
	}
	cp := cloneMeshJob(stored)
	store.mu.Unlock()
	op := map[string]string{
		meshKindFile: audit.OpMeshFile, meshKindTask: audit.OpMeshTask,
		meshKindExec: audit.OpMeshExec,
	}[cp.Kind]
	if op == "" {
		op = audit.OpMeshFolder
	}
	s.auditLog(fromID, op, fmt.Sprintf("%s %s -> %s %s %s", cp.ID, fromName, to.Name, cp.Kind, meshJobSubject(cp)), cp.Status)
	return cp, http.StatusOK, ""
}

// meshSpoolFileJob queues an in-memory file for delivery to a
// node through the same spool + meshCreate path as node uploads
// (job persisted before the spool rename; a crash in between
// leaves a job startup recovery marks failed). For small
// server-minted files (reviewer provision); node uploads keep
// their streaming/quota path in meshSendFileHandler. Content
// is never audited — meshCreate logs only the file name.
func (s *Server) meshSpoolFileJob(from *token.Token, to *token.Token, name string, content []byte) (*meshJob, int, string) {
	store := s.ensureMesh()
	if int64(len(content)) > store.limits.maxFileBytes {
		return nil, http.StatusRequestEntityTooLarge, "file exceeds mesh relay limit"
	}
	if err := os.MkdirAll(s.meshSpoolDir(), 0o700); err != nil {
		return nil, http.StatusInternalServerError, "spool dir: " + err.Error()
	}
	tmp, err := os.CreateTemp(s.meshSpoolDir(), "upload-*")
	if err != nil {
		return nil, http.StatusInternalServerError, "spool temp: " + err.Error()
	}
	tmpName := tmp.Name()
	// Spool holds the bytes until the node collects them: owner
	// only, same as the token store.
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, http.StatusInternalServerError, "spool write: " + err.Error()
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, http.StatusInternalServerError, "spool close: " + err.Error()
	}
	sum := sha256.Sum256(content)
	job, status, msg := s.meshCreate(from, to, &meshJob{
		Kind: meshKindFile, FileName: name,
		FileSize: int64(len(content)), SHA256: hex.EncodeToString(sum[:]),
	})
	if msg != "" {
		_ = os.Remove(tmpName)
		return nil, status, msg
	}
	if err := os.Rename(tmpName, filepath.Join(s.meshSpoolDir(), job.ID)); err != nil {
		_ = os.Remove(tmpName)
		s.meshFailJob(job.ID, "spool rename failed: "+err.Error())
		return nil, http.StatusInternalServerError, "spool rename: " + err.Error()
	}
	return job, http.StatusOK, ""
}

// meshPayloadHash binds approval to the exact job payload.
func meshPayloadHash(j *meshJob) string {
	return policy.PayloadHash(policy.Request{
		Tool: j.Kind, Command: j.Command, Target: j.Path,
		TokenID: j.FromID, NodeID: j.ToID, CrossNode: true,
		Args: []string{j.Title, j.Body, j.FileName, j.SHA256},
	})
}

func meshJobSubject(j *meshJob) string {
	subject := meshJobSubjectRaw(j)
	if len(subject) > 200 {
		subject = subject[:200] + "…"
	}
	return subject
}

func meshJobSubjectRaw(j *meshJob) string {
	switch j.Kind {
	case meshKindFile:
		return j.FileName
	case meshKindExec:
		return j.Command
	case meshKindTask:
		return j.Title
	default:
		return j.Path
	}
}

func (s *Server) meshGet(id string) (*meshJob, bool) {
	store := s.ensureMesh()
	store.mu.Lock()
	defer store.mu.Unlock()
	j, ok := store.jobs[id]
	if !ok {
		return nil, false
	}
	return cloneMeshJob(j), true
}

func (s *Server) meshList() []meshJob {
	store := s.ensureMesh()
	store.mu.Lock()
	defer store.mu.Unlock()
	out := make([]meshJob, 0, len(store.jobs))
	for _, j := range store.jobs {
		out = append(out, *cloneMeshJob(j))
	}
	sort.Slice(out, func(i, k int) bool { return out[i].CreatedAt.After(out[k].CreatedAt) })
	return out
}

// --- node-facing handlers (Bearer auth via requireAuth) ---

// meshSendFileHandler receives a raw file body into the spool and
// enqueues delivery to the target node. Query: to, name, sha256.
// Relay limits (mesh_limits.go) are enforced before and during the
// spool write; every refusal is audited. All refusals happen before
// the body is read, and clients send Expect: 100-continue (protocol
// v1, docs/protocol.md in the MuseMesh repo) so a refused large
// upload gets its 403/413/429/507 response instead of a connection
// reset mid-body: Go's server only sends 100 Continue once this
// handler starts reading.
func (s *Server) meshSendFileHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	store := s.ensureMesh() // startup recovery must run before any spool write
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	to, status, msg := s.resolveMeshTarget(q.Get("to"))
	if msg != "" {
		writeAPIError(w, status, msg)
		return
	}
	name := filepath.Base(strings.TrimSpace(q.Get("name")))
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		writeAPIError(w, http.StatusBadRequest, "bad file name")
		return
	}
	// A disabled target resolved by account_id gets the honest
	// reason, not the switch-off wording: the fix differs (re-enable
	// the account vs flip a mesh switch).
	if to.Status != token.StatusActive {
		s.auditLog(tok.ID, audit.OpMeshFile, "upload -> "+to.Name, "refused: target account disabled")
		writeAPIError(w, http.StatusForbidden, "目标账号已停用（target account is disabled），不能接收文件；请先在 MB 账号页启用该账号")
		return
	}
	// Permission precheck BEFORE spooling a single byte: a
	// switched-off node must not be able to fill the disk.
	if !tok.Mesh.CanFileTransfer() || !to.Mesh.CanFileTransfer() || tok.ID == to.ID {
		s.auditLog(tok.ID, audit.OpMeshFile, "upload -> "+to.Name, "refused: file transfer switch off or self")
		writeAPIError(w, http.StatusForbidden, "file transfer switch is off for sender or receiver")
		return
	}
	wantSHA := strings.ToLower(strings.TrimSpace(q.Get("sha256")))
	if len(wantSHA) != 64 {
		writeAPIError(w, http.StatusBadRequest, "sha256 query param required")
		return
	}
	limits := store.limits
	if r.ContentLength > limits.maxFileBytes {
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "refused: file exceeds relay size limit")
		writeAPIError(w, http.StatusRequestEntityTooLarge, "file exceeds mesh relay limit")
		return
	}
	release, ok := store.transfers.acquire(tok.ID, limits)
	if !ok {
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "refused: transfer concurrency limit")
		w.Header().Set("Retry-After", "10")
		writeAPIError(w, http.StatusTooManyRequests, "too many concurrent mesh transfers, retry later")
		return
	}
	defer release()
	// Reserve quota before reading a byte, counted under the store
	// lock together with spool-on-disk: without reservation two
	// concurrent uploads each pass against the same free space and
	// jointly overshoot. Declared length reserves exactly that;
	// unknown length (chunked) reserves the tighter of the file cap
	// and what remains, and the read cap below enforces it.
	// In-flight upload-* temps are excluded from the disk scan —
	// their bytes are already covered by their reservation.
	store.mu.Lock()
	var spoolTotal int64
	if entries, err := os.ReadDir(s.meshSpoolDir()); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "upload-") {
				continue
			}
			if info, err := e.Info(); err == nil {
				spoolTotal += info.Size()
			}
		}
	}
	remaining := limits.spoolQuota - spoolTotal - store.spoolReserved
	declared := r.ContentLength > 0
	var reserve int64
	switch {
	case declared && r.ContentLength > remaining:
		store.mu.Unlock()
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "refused: spool quota full")
		writeAPIError(w, http.StatusInsufficientStorage, "mesh spool quota full, try later")
		return
	case declared:
		reserve = r.ContentLength
	case remaining <= 0:
		store.mu.Unlock()
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "refused: spool quota full")
		writeAPIError(w, http.StatusInsufficientStorage, "mesh spool quota full, try later")
		return
	default:
		reserve = limits.maxFileBytes
		if remaining < reserve {
			reserve = remaining
		}
	}
	store.spoolReserved += reserve
	store.mu.Unlock()
	reserveReleased := false
	releaseReserve := func() {
		if reserveReleased {
			return
		}
		reserveReleased = true
		store.mu.Lock()
		store.spoolReserved -= reserve
		store.mu.Unlock()
	}
	defer releaseReserve()
	if err := os.MkdirAll(s.meshSpoolDir(), 0o700); err != nil {
		writeError(w, err)
		return
	}
	tmp, err := os.CreateTemp(s.meshSpoolDir(), "upload-*")
	if err != nil {
		writeError(w, err)
		return
	}
	tmpName := tmp.Name()
	h := sha256.New()
	// Read at most one byte past the reservation (itself bounded by
	// the file cap and the quota), paced so the relay cannot
	// saturate the channel reports and heartbeats share.
	readCap := reserve
	if limits.maxFileBytes < readCap {
		readCap = limits.maxFileBytes
	}
	body := newPacedReader(io.LimitReader(r.Body, readCap+1), limits.rateBytesPerSec)
	size, err := io.Copy(io.MultiWriter(tmp, h), body)
	_ = tmp.Close()
	if err != nil {
		_ = os.Remove(tmpName)
		writeError(w, err)
		return
	}
	if size > limits.maxFileBytes {
		_ = os.Remove(tmpName)
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "refused: file exceeds relay size limit")
		writeAPIError(w, http.StatusRequestEntityTooLarge, "file exceeds mesh relay limit")
		return
	}
	if size > reserve {
		// Only reachable with unknown declared length: the body
		// outgrew the quota that was free when it started.
		_ = os.Remove(tmpName)
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "refused: spool quota full")
		writeAPIError(w, http.StatusInsufficientStorage, "mesh spool quota full, try later")
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != wantSHA {
		_ = os.Remove(tmpName)
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "sha256_mismatch")
		writeAPIError(w, http.StatusBadRequest, "sha256 mismatch: upload corrupted, nothing queued")
		return
	}
	// The job record is persisted before the spool rename: a crash in
	// between leaves a job whose spool is missing, which startup
	// recovery marks failed — never a spool file nobody owns.
	job, status, msg := s.meshCreate(tok, to, &meshJob{
		Kind: meshKindFile, FileName: name, FileSize: size, SHA256: wantSHA,
	})
	if msg != "" {
		_ = os.Remove(tmpName)
		s.auditLog(tok.ID, audit.OpMeshFile, name+" -> "+to.Name, "refused: "+msg)
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "10")
		}
		writeAPIError(w, status, msg)
		return
	}
	if err := os.Rename(tmpName, filepath.Join(s.meshSpoolDir(), job.ID)); err != nil {
		_ = os.Remove(tmpName)
		s.meshFailJob(job.ID, "spool rename failed: "+err.Error())
		writeError(w, err)
		return
	}
	// The spool file is on disk under its job id now and counted by
	// future scans; drop the reservation so it is not double-counted.
	releaseReserve()
	writeJSON(w, http.StatusOK, map[string]any{"job_id": job.ID, "status": job.Status, "size": size})
}

// meshFailJob marks a job failed and persists it (best effort: the
// in-memory state is already the safer one).
func (s *Server) meshFailJob(id, reason string) {
	store := s.ensureMesh()
	store.mu.Lock()
	defer store.mu.Unlock()
	if j, ok := store.jobs[id]; ok && meshJobActive(j.Status) {
		j.Status = meshFailed
		j.Error = reason
		j.UpdatedAt = time.Now()
		if err := store.persistLocked(); err != nil {
			log.Printf("musebridge: persist mesh job failure %s: %v", id, err)
		}
	}
}

// meshDownloadHandler serves a spooled file to its receiver only,
// under the same concurrency and pacing limits as uploads. The job
// must be running (claimed) and the file-transfer switches are
// re-checked at download time: turning a switch off after upload or
// claim must stop the bytes, not just new submissions. Terminal jobs
// (done/failed/rejected) never serve bytes again. The check also
// holds for the whole transfer, not just its first byte: the copy
// runs in chunks and re-verifies job status and switches before
// each chunk is written, so revoking permission (or the job ending)
// mid-download truncates the transfer at the next chunk. No lock is
// held across the copy — each re-check takes the store/token locks
// only briefly, so claim/result/perms changes never block behind a
// paced download.
func (s *Server) meshDownloadHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	job, ok := s.meshGet(r.PathValue("id"))
	if !ok || job.Kind != meshKindFile {
		writeAPIError(w, http.StatusNotFound, "file job not found")
		return
	}
	if job.ToID != tok.ID {
		writeAPIError(w, http.StatusForbidden, "only the receiver may download this file")
		return
	}
	if job.Status != meshRunning {
		s.auditLog(tok.ID, audit.OpMeshFile, "download "+job.ID, "refused: job not running ("+job.Status+")")
		writeAPIError(w, http.StatusConflict, "file job is not claimed/running; claim it before downloading")
		return
	}
	if !s.meshJobStillAllowed(job) {
		s.auditLog(tok.ID, audit.OpMeshFile, "download "+job.ID, "refused: file transfer switch off or account disabled")
		writeAPIError(w, http.StatusForbidden, "file transfer switch is off for sender or receiver")
		return
	}
	store := s.ensureMesh()
	release, ok := store.transfers.acquire(tok.ID, store.limits)
	if !ok {
		s.auditLog(tok.ID, audit.OpMeshFile, "download "+job.ID, "refused: transfer concurrency limit")
		w.Header().Set("Retry-After", "10")
		writeAPIError(w, http.StatusTooManyRequests, "too many concurrent mesh transfers, retry later")
		return
	}
	defer release()
	f, err := os.Open(filepath.Join(s.meshSpoolDir(), job.ID))
	if err != nil {
		writeAPIError(w, http.StatusGone, "spooled file already collected")
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Mesh-SHA256", job.SHA256)
	if info, err := f.Stat(); err == nil {
		// Declaring the full length makes a truncated transfer a
		// protocol-visible short body, not a silently short file.
		w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	}
	src := newPacedReader(f, store.limits.rateBytesPerSec)
	buf := make([]byte, 32<<10)
	var sent int64
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			cur, ok := s.meshGet(job.ID)
			if !ok || cur.Status != meshRunning || !s.meshJobStillAllowed(cur) {
				status := "gone"
				if ok {
					status = cur.Status
				}
				s.auditLog(tok.ID, audit.OpMeshFile, "download "+job.ID,
					fmt.Sprintf("interrupted: permission revoked or job no longer running (%s) after %d bytes", status, sent))
				return
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return // client went away; nothing to audit as refusal
			}
			sent += int64(n)
		}
		if rerr != nil {
			return // EOF (normal completion) or spool read error
		}
	}
}

// resolveMeshTarget turns the caller-supplied target into an
// account. Nodes address peers by the names humans use, so all
// three spellings resolve: exact account_id first (the canonical,
// unambiguous form; a disabled account still resolves by id so the
// caller gets the honest "disabled" refusal downstream), then
// account name and node-reported name (nodeStatusHandler's name
// field, kept in the node registry) among active accounts. A name
// matching several distinct accounts is never guessed: 409 lists
// the candidates （账号名/节点名 + id suffix) so the caller can
// retry with the account_id from GET /api/v1/mesh/peers. No match
// is a 404 listing the available active target names (account and
// node spellings). Error text never carries hashes or secrets.
func (s *Server) resolveMeshTarget(to string) (*token.Token, int, string) {
	to = strings.TrimSpace(to)
	list, err := s.tokens.List()
	if err != nil {
		return nil, http.StatusInternalServerError, "读取账号名单失败：" + err.Error()
	}
	byID := make(map[string]token.Public, len(list))
	for _, p := range list {
		byID[p.ID] = p
	}
	if p, ok := byID[to]; ok && to != "" {
		tok, err := s.tokens.Get(p.ID)
		if err != nil {
			return nil, http.StatusInternalServerError, "读取目标账号失败：" + err.Error()
		}
		return tok, http.StatusOK, ""
	}
	// Node names as reported to nodeStatusHandler (registry Name);
	// snapshot once so matching, the 404 available list and the 409
	// candidate labels all see the same names.
	s.ensureNodes()
	s.nodes.mu.Lock()
	nodeNames := make(map[string]string, len(s.nodes.nodes))
	for id, n := range s.nodes.nodes {
		nodeNames[id] = n.Name
	}
	s.nodes.mu.Unlock()

	matched := map[string]token.Public{}
	for _, p := range list {
		if p.Status != token.StatusActive {
			continue
		}
		if to != "" && (p.Name == to || nodeNames[p.ID] == to) {
			matched[p.ID] = p
		}
	}
	switch len(matched) {
	case 1:
		for id := range matched {
			tok, err := s.tokens.Get(id)
			if err != nil {
				return nil, http.StatusInternalServerError, "读取目标账号失败：" + err.Error()
			}
			return tok, http.StatusOK, ""
		}
	case 0:
		return nil, http.StatusNotFound, meshTargetNotFoundMsg(to, list, nodeNames)
	default:
		cands := make([]token.Public, 0, len(matched))
		for _, p := range matched {
			cands = append(cands, p)
		}
		sort.Slice(cands, func(i, k int) bool {
			if cands[i].Name != cands[k].Name {
				return cands[i].Name < cands[k].Name
			}
			return cands[i].ID < cands[k].ID
		})
		parts := make([]string, 0, len(cands))
		for _, p := range cands {
			parts = append(parts, meshCandidateLabel(p, nodeNames[p.ID]))
		}
		return nil, http.StatusConflict, fmt.Sprintf(
			"目标「%s」对应多个账号，不能猜你要发给谁：%s。请改用 account_id（GET /api/v1/mesh/peers 可查每个账号的 account_id）",
			to, strings.Join(parts, "、"))
	}
	return nil, http.StatusInternalServerError, "目标解析失败"
}

func meshIDSuffix(id string) string {
	if len(id) > 6 {
		return id[len(id)-6:]
	}
	return id
}

// meshCandidateLabel labels one 409 candidate with both spellings
// when they differ, so the caller can tell whether the collision
// is on the account name, the node name, or one of each.
func meshCandidateLabel(p token.Public, nodeName string) string {
	if nodeName != "" && nodeName != p.Name {
		return "账号名 " + p.Name + " / 节点名 " + nodeName + "（…" + meshIDSuffix(p.ID) + "）"
	}
	return "账号名 " + p.Name + "（…" + meshIDSuffix(p.ID) + "）"
}

// meshTargetNotFoundMsg names the available (active) targets so a
// node that guessed a name can correct itself without a round trip
// to the user. Both spellings are listed — account name, plus the
// node-reported name when it differs — since both resolve. A
// spelling shared by several accounts carries an id suffix,
// mirroring the 409 candidate format.
func meshTargetNotFoundMsg(to string, list []token.Public, nodeNames map[string]string) string {
	spellings := func(p token.Public) []string {
		out := []string{p.Name}
		if nn := nodeNames[p.ID]; nn != "" && nn != p.Name {
			out = append(out, nn)
		}
		return out
	}
	counts := map[string]int{}
	for _, p := range list {
		if p.Status == token.StatusActive {
			for _, name := range spellings(p) {
				counts[name]++
			}
		}
	}
	names := []string{}
	for _, p := range list {
		if p.Status != token.StatusActive {
			continue
		}
		for _, name := range spellings(p) {
			if counts[name] > 1 {
				name += "（…" + meshIDSuffix(p.ID) + "）"
			}
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return fmt.Sprintf("找不到目标「%s」，现在没有可用的活跃账号", to)
	}
	return fmt.Sprintf("找不到目标「%s」。可用目标：%s（也可以用 GET /api/v1/mesh/peers 查 account_id 再发）",
		to, strings.Join(names, "、"))
}

// meshPeer is one row of GET /api/v1/mesh/peers: every account
// merged with its node registry status. No hash, no secret — only
// what a node needs to pick a target and address it unambiguously.
type meshPeer struct {
	AccountID string `json:"account_id"`
	Name      string `json:"name"`
	NodeName  string `json:"node_name,omitempty"`
	Status    string `json:"status"`
	Online    bool   `json:"online"`
	VirtualIP string `json:"virtual_ip,omitempty"`
	NetworkUp bool   `json:"network_up"`
	Version   string `json:"version,omitempty"`
	Self      bool   `json:"self"`
}

// meshPeersHandler lists the mesh directory for an authenticated
// node: account_id/name/online/virtual_ip/network_up/version per
// account, self marked. Accounts whose node tool never reported
// appear offline with no node fields — honest absence. A stale
// report never claims network_up.
func (s *Server) meshPeersHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	now := time.Now()
	s.ensureNodes()
	s.nodes.mu.Lock()
	reported := make(map[string]nodeStatus, len(s.nodes.nodes))
	for id, n := range s.nodes.nodes {
		reported[id] = *n
	}
	s.nodes.mu.Unlock()

	list, err := s.tokens.List()
	if err != nil {
		writeError(w, err)
		return
	}
	peers := make([]meshPeer, 0, len(list))
	for _, p := range list {
		peer := meshPeer{
			AccountID: p.ID, Name: p.Name, Status: p.Status,
			VirtualIP: p.VirtualIP, Self: p.ID == tok.ID,
		}
		if n, ok := reported[p.ID]; ok {
			// Node-reported name (account name when the node
			// reported none) — the spelling resolveMeshTarget
			// accepts alongside the account name.
			peer.NodeName = n.Name
			peer.Online = now.Sub(n.LastSeen) <= nodeStaleAfter
			peer.NetworkUp = peer.Online && n.NetworkUp
			peer.Version = n.Version
			if n.VirtualIP != "" {
				peer.VirtualIP = n.VirtualIP
			}
		}
		peers = append(peers, peer)
	}
	sort.Slice(peers, func(i, k int) bool {
		if peers[i].Name != peers[k].Name {
			return peers[i].Name < peers[k].Name
		}
		return peers[i].AccountID < peers[k].AccountID
	})
	writeJSON(w, http.StatusOK, map[string]any{"peers": peers})
}

type meshSubmitReq struct {
	To      string `json:"to"`
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Content string `json:"content"`
	Command string `json:"command"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Confirm bool   `json:"confirm"`
}

func (s *Server) meshSubmit(from *token.Token, req meshSubmitReq) (*meshJob, int, string) {
	to, status, msg := s.resolveMeshTarget(req.To)
	if msg != "" {
		return nil, status, msg
	}
	if len(req.Command) > 4096 || len(req.Body) > 65536 || len(req.Content) > 1<<20 || len(req.Path) > 1024 {
		return nil, http.StatusBadRequest, "mesh job field too large"
	}
	if req.Kind == meshKindExec && strings.TrimSpace(req.Command) == "" {
		return nil, http.StatusBadRequest, "command required"
	}
	if req.Kind == meshKindFolderDelete && !req.Confirm {
		return nil, http.StatusBadRequest, "folder delete requires confirm=true (二次确认)"
	}
	return s.meshCreate(from, to, &meshJob{
		Kind: req.Kind, Path: req.Path, Content: req.Content,
		Command: req.Command, Title: req.Title, Body: req.Body,
	})
}

// meshNodeSubmitHandler: a node sends a task/exec request to a peer.
func (s *Server) meshNodeSubmitHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req meshSubmitReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Kind != meshKindTask && req.Kind != meshKindExec {
		writeAPIError(w, http.StatusForbidden, "nodes may only submit task or exec jobs")
		return
	}
	job, status, msg := s.meshSubmit(tok, req)
	if msg != "" {
		s.auditLog(tok.ID, audit.OpMeshExec, req.Kind+" -> "+req.To, "refused: "+msg)
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "10")
		}
		writeAPIError(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// meshClaimHandler hands the calling node its pending jobs and marks
// them running. Pending-approval jobs are never claimable. All state
// changes of one claim persist together; if the write fails the claim
// is rolled back and refused, so a node never runs a job MB would
// forget it handed out.
func (s *Server) meshClaimHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	store := s.ensureMesh()
	// Collect candidates, re-check permissions outside the store lock
	// (token store has its own), then claim at most 10 per poll so a
	// claim response can never blow the client read cap and silently
	// strand jobs in running.
	store.mu.Lock()
	var candidates []meshJob
	for _, j := range store.jobs {
		if j.ToID != tok.ID {
			continue
		}
		if j.Status == meshPending ||
			(j.Status == meshRunning && time.Since(j.UpdatedAt) > 5*time.Minute) {
			candidates = append(candidates, *cloneMeshJob(j))
		}
	}
	store.mu.Unlock()
	sort.Slice(candidates, func(i, k int) bool { return candidates[i].CreatedAt.Before(candidates[k].CreatedAt) })
	allowed := map[string]bool{}
	for i := range candidates {
		allowed[candidates[i].ID] = s.meshJobStillAllowed(&candidates[i])
	}

	type transition struct {
		job             *meshJob
		status, errText string
		updatedAt       time.Time
	}
	var transitions []transition
	apply := func(j *meshJob, status, errText string) {
		transitions = append(transitions, transition{j, j.Status, j.Error, j.UpdatedAt})
		j.Status, j.Error, j.UpdatedAt = status, errText, time.Now()
	}
	var out []meshJob
	var rejected []meshJob
	store.mu.Lock()
	for i := range candidates {
		j := store.jobs[candidates[i].ID]
		if j == nil || j.ToID != tok.ID {
			continue
		}
		if j.Status == meshRunning && time.Since(j.UpdatedAt) > 5*time.Minute {
			apply(j, meshPending, j.Error) // node died mid-job: requeue
		}
		if j.Status != meshPending {
			continue
		}
		if j.PayloadHash != "" && j.PayloadHash != meshPayloadHash(j) {
			apply(j, meshRejected, "payload changed since approval (hash mismatch)")
			rejected = append(rejected, *cloneMeshJob(j))
			continue
		}
		if !allowed[j.ID] {
			apply(j, meshRejected, "permission switched off or account disabled before claim")
			rejected = append(rejected, *cloneMeshJob(j))
			continue
		}
		if len(out) >= 10 {
			continue
		}
		apply(j, meshRunning, j.Error)
		out = append(out, *cloneMeshJob(j))
	}
	if len(transitions) > 0 {
		if err := store.persistLocked(); err != nil {
			for _, tr := range transitions {
				tr.job.Status, tr.job.Error, tr.job.UpdatedAt = tr.status, tr.errText, tr.updatedAt
			}
			store.mu.Unlock()
			writeAPIError(w, http.StatusInternalServerError, "persist mesh claim failed: "+err.Error())
			return
		}
	}
	store.mu.Unlock()
	for _, j := range rejected {
		// A rejected file job will never be downloadable; drop its
		// spool copy now instead of leaking quota until restart.
		if j.Kind == meshKindFile {
			_ = os.Remove(filepath.Join(s.meshSpoolDir(), j.ID))
		}
		s.auditLog(tok.ID, audit.OpMeshApprove, j.ID+" "+j.Kind, "rejected at claim: permission off")
	}
	sort.Slice(out, func(i, k int) bool { return out[i].CreatedAt.Before(out[k].CreatedAt) })
	if out == nil {
		out = []meshJob{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

// meshResultHandler records the target node's outcome. File jobs clear
// their spool copy on success (mailbox, not storage).
func (s *Server) meshResultHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		OK     bool   `json:"ok"`
		Result string `json:"result"`
		Error  string `json:"error"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Result) > 1<<20 {
		writeAPIError(w, http.StatusBadRequest, "result too large")
		return
	}
	store := s.ensureMesh()
	store.mu.Lock()
	j, ok := store.jobs[r.PathValue("id")]
	if !ok {
		store.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "job not found")
		return
	}
	if j.ToID != tok.ID {
		store.mu.Unlock()
		writeAPIError(w, http.StatusForbidden, "only the target node may report this job")
		return
	}
	if j.Status != meshRunning {
		store.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "job already finished")
		return
	}
	prev := *cloneMeshJob(j)
	j.Result, j.Error = req.Result, req.Error
	if req.OK {
		j.Status = meshDone
	} else {
		j.Status = meshFailed
	}
	j.UpdatedAt = time.Now()
	kind, subject, fromName := j.Kind, meshJobSubject(j), j.FromName
	if err := store.persistLocked(); err != nil {
		*j = prev // stay running so the node can report again
		store.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "persist mesh result failed: "+err.Error())
		return
	}
	store.mu.Unlock()
	if kind == meshKindFile {
		// Done or failed, the mailbox copy is dead weight: a failed
		// delivery is not re-downloadable (download requires
		// running), so keeping it only leaks spool quota.
		_ = os.Remove(filepath.Join(s.meshSpoolDir(), r.PathValue("id")))
	}
	op := audit.OpMeshFolder
	switch kind {
	case meshKindFile:
		op = audit.OpMeshFile
	case meshKindTask:
		op = audit.OpMeshTask
	case meshKindExec:
		op = audit.OpMeshExec
	}
	result := "ok"
	if !req.OK {
		result = "failed: " + req.Error
	}
	s.auditLog(tok.ID, op, fmt.Sprintf("%s %s <- %s %s", r.PathValue("id"), subject, fromName, kind), result)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// meshJobGetHandler lets sender or receiver poll one job.
func (s *Server) meshJobGetHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	job, ok := s.meshGet(r.PathValue("id"))
	if !ok {
		writeAPIError(w, http.StatusNotFound, "job not found")
		return
	}
	if job.FromID != tok.ID && job.ToID != tok.ID {
		writeAPIError(w, http.StatusForbidden, "not your job")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// --- local console handlers (user, loopback/session gated upstream) ---

func (s *Server) localMeshPermsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Mesh token.MeshPerms `json:"mesh"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// Whitelist entries are validated + normalized server-side (the
	// console UI pre-checks, but the API must not trust it): shell
	// metacharacters and empty entries are refused, duplicates
	// dropped, so what is stored is exactly what can match.
	if err := req.Mesh.Normalize(); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	whitelist, err := token.ValidateExecWhitelist(req.Mesh.ExecWhitelist)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Mesh.ExecWhitelist = whitelist
	id := r.PathValue("id")
	if cur, err := s.tokens.Get(id); err == nil && cur.EffectiveRole() == token.RoleReviewer && !req.Mesh.Empty() {
		// A reviewer is not a mesh node: no file transfer, no
		// remote folder, no cross-exec. Clearing back to the
		// empty/report tier stays allowed.
		writeAPIError(w, http.StatusBadRequest, "审查者身份不能设置组网/互传权限（mesh）：它不是节点，只能看审查队列和裁决")
		return
	}
	if err := s.tokens.SetMesh(id, req.Mesh); err != nil {
		writeError(w, err)
		return
	}
	s.auditLog("local", audit.OpMeshPerms, id, fmt.Sprintf("role=%s file=%v folder=%v write=%v delete=%v exec=%v whitelist=%d",
		req.Mesh.Role, req.Mesh.FileTransfer, req.Mesh.RemoteFolder, req.Mesh.FolderWrite, req.Mesh.FolderDelete, req.Mesh.CrossExec, len(req.Mesh.ExecWhitelist)))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) localMeshJobsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"jobs": s.meshList()})
	case http.MethodPost:
		var req meshSubmitReq
		if !decodeJSON(w, r, &req) {
			return
		}
		job, status, msg := s.meshSubmit(nil, req)
		if msg != "" {
			if status == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "10")
			}
			writeAPIError(w, status, msg)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"job": job})
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) localMeshDecideHandler(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var decideReq struct {
			Reason string `json:"reason"`
		}
		if r.ContentLength > 0 {
			_ = json.NewDecoder(r.Body).Decode(&decideReq)
		}
		store := s.ensureMesh()
		store.mu.Lock()
		j, ok := store.jobs[r.PathValue("id")]
		if !ok {
			store.mu.Unlock()
			writeAPIError(w, http.StatusNotFound, "job not found")
			return
		}
		if j.Status != meshPendingApproval {
			store.mu.Unlock()
			writeAPIError(w, http.StatusConflict, "job is not waiting for approval")
			return
		}
		if j.ApprovalExp != nil && time.Now().After(*j.ApprovalExp) {
			j.Status = meshRejected
			j.Error = "approval expired before decision"
			j.UpdatedAt = time.Now()
			_ = store.persistLocked()
			store.mu.Unlock()
			writeAPIError(w, http.StatusGone, "approval expired; submit again")
			return
		}
		// Every decision persists before it is reported (same pattern
		// as claim/result): an approval the user clicked must survive
		// an MB restart, and a rejection must not resurrect as
		// pending_approval. Persist failure rolls back to
		// pending_approval and answers 500 so the user can retry.
		prev := *cloneMeshJob(j)
		permOff := approve && !s.meshJobStillAllowed(j)
		switch {
		case permOff:
			j.Status = meshRejected
			j.Error = "permission switched off before approval"
		case approve:
			j.Status = meshPending
			exp := time.Now().Add(30 * time.Minute)
			j.ApprovalExp = &exp
		default:
			j.Status = meshRejected
			j.RejectReason = decideReq.Reason
			if decideReq.Reason != "" {
				j.Error = "rejected by user: " + decideReq.Reason
			}
		}
		j.UpdatedAt = time.Now()
		subject, fromName, toName := meshJobSubject(j), j.FromName, j.ToName
		if err := store.persistLocked(); err != nil {
			*j = prev
			store.mu.Unlock()
			s.auditLog("local", audit.OpMeshApprove, r.PathValue("id"), "persist_failed: "+err.Error())
			writeAPIError(w, http.StatusInternalServerError, "persist mesh decision failed: "+err.Error())
			return
		}
		store.mu.Unlock()
		if permOff {
			s.auditLog("local", audit.OpMeshApprove, r.PathValue("id"), "rejected: permission off")
			writeAPIError(w, http.StatusForbidden, "permission for this job was switched off")
			return
		}
		verdict := "approved"
		if !approve {
			verdict = "rejected"
		}
		s.auditLog("local", audit.OpMeshApprove, fmt.Sprintf("%s %s -> %s: %s", r.PathValue("id"), fromName, toName, subject), verdict)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": verdict})
	}
}

// localMeshAuditHandler exposes mesh audit entries (real log tail,
// filtered) for the node console audit section.
func (s *Server) localMeshAuditHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	entries, err := s.audit.Tail(100000)
	if err != nil {
		writeError(w, err)
		return
	}
	wantToken := r.URL.Query().Get("token_id")
	out := []audit.Entry{}
	for _, e := range entries {
		if !strings.HasPrefix(e.Op, "mesh_") {
			continue
		}
		if wantToken != "" && e.TokenID != wantToken {
			continue
		}
		out = append(out, e)
	}
	if len(out) > 200 {
		out = out[len(out)-200:]
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out})
}

// meshRevokeNode cancels a node's pending jobs and drops its registry
// entry. Called when the account is removed/revoked so a dead identity
// leaves no claimable work behind.
func (s *Server) meshRevokeNode(tokenID string) {
	store := s.ensureMesh()
	store.mu.Lock()
	for _, j := range store.jobs {
		if (j.ToID == tokenID || j.FromID == tokenID) && meshJobActive(j.Status) {
			j.Status = meshRejected
			j.Error = "node identity revoked"
			j.UpdatedAt = time.Now()
			if j.Kind == meshKindFile {
				_ = os.Remove(filepath.Join(s.meshSpoolDir(), j.ID))
			}
		}
	}
	// Revocation stays in force in memory even if the write fails:
	// resurrecting claimable work for a revoked node is worse.
	if err := store.persistLocked(); err != nil {
		log.Printf("musebridge: persist mesh revoke %s: %v", tokenID, err)
		s.auditLog("local", audit.OpMeshRevoke, tokenID, "persist_failed: "+err.Error())
	}
	store.mu.Unlock()
	s.ensureNodes()
	s.nodes.mu.Lock()
	delete(s.nodes.nodes, tokenID)
	s.nodes.mu.Unlock()
	s.auditLog("local", audit.OpMeshRevoke, tokenID, "pending jobs cancelled, registry entry dropped")
}
