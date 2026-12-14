// Package exec owns running commands: starting the launcher
// directly (os/exec, no 1MCP), watching the job, timing it out,
// cancelling it by killing the launcher (the Job Object then kills
// the whole tree), and remembering each job and its result for the
// long-poll query. Approval belongs to the Muse app (2026-12-08);
// a submitted job runs at once once the gateway's hard boundaries
// (token switch, authorized directory, fresh progress report) pass.
package exec

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Result statuses: a job is "running", then one of done / failed /
// cancelled / timeout.
const (
	StatusRunning   = "running"
	StatusDone      = "done"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusTimeout   = "timeout"
)

// IsTerminal reports whether an execution status is final.
func IsTerminal(status string) bool {
	switch status {
	case StatusDone, StatusFailed, StatusCancelled, StatusTimeout:
		return true
	}
	return false
}

// Job is one submitted command.
type Job struct {
	ID         string    `json:"job_id"`
	TokenID    string    `json:"token_id"`
	TaskID     string    `json:"task_id,omitempty"`
	Mode       string    `json:"mode"`
	Program    string    `json:"program"`
	Args       []string  `json:"args"`
	Command    string    `json:"command"`
	Cwd        string    `json:"cwd"`
	Root       string    `json:"root"`
	TimeoutSec int       `json:"timeout_sec"`
	Sandbox    bool      `json:"sandbox,omitempty"`
	NetAllow   []string  `json:"net_allow,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// JobStore remembers submitted jobs in memory (newest last). A
// restart drops them; results are gone with the process either way.
type JobStore struct {
	mu      sync.Mutex
	jobs    map[string]*Job
	order   []string
	version int64
	notify  chan struct{}
}

func NewJobStore() *JobStore {
	return &JobStore{jobs: map[string]*Job{}, notify: make(chan struct{}, 1)}
}

// Notify is the runner's completion hook: it bumps the version so
// pollers see the change.
func (s *JobStore) Notify() {
	s.mu.Lock()
	s.version++
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// cloneJob deep-copies a job (Args/NetAllow slices included).
// The store never hands out its own pointers and never keeps a
// caller's: handlers marshal jobs outside the store lock while
// other goroutines submit/cancel, so a shared *Job (or shared
// slice backing) is a data race waiting for -race to find it.
func cloneJob(j *Job) *Job {
	if j == nil {
		return nil
	}
	out := *j
	out.Args = append([]string(nil), j.Args...)
	out.NetAllow = append([]string(nil), j.NetAllow...)
	return &out
}

// Add records a new job and returns a copy with its id assigned.
// The store keeps its own clone; the caller's struct is not
// retained or mutated.
func (s *JobStore) Add(j *Job) (*Job, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, fmt.Errorf("random job id: %w", err)
	}
	stored := cloneJob(j)
	stored.ID = "job_" + hex.EncodeToString(b[:])
	stored.CreatedAt = time.Now().UTC()
	if stored.TimeoutSec <= 0 {
		stored.TimeoutSec = 60
	}
	s.mu.Lock()
	s.jobs[stored.ID] = stored
	s.order = append(s.order, stored.ID)
	if len(s.order) > 200 {
		delete(s.jobs, s.order[0])
		s.order = s.order[1:]
	}
	s.version++
	s.mu.Unlock()
	return cloneJob(stored), nil
}

// Snapshot returns a deep copy of one job by id, or nil.
func (s *JobStore) Snapshot(id string) *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneJob(s.jobs[id])
}

// Recent returns deep copies of the newest n jobs, newest first.
func (s *JobStore) Recent(n int) []*Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []*Job{}
	for i := len(s.order) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, cloneJob(s.jobs[s.order[i]]))
	}
	return out
}

// Version is the poll counter.
func (s *JobStore) Version() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Result is one job's execution outcome. Output is the child's
// stdout followed by its stderr (the launcher forwards both
// byte for byte; the split is lost, the content is complete).
// ExitCode is nil while the job is still running. While a job
// runs, Output in a snapshot is the output so far (read live
// from the stdout/stderr buffers); once finished it is the full
// output recorded by finish.
type Result struct {
	JobID             string         `json:"job_id"`
	Status            string         `json:"status"`
	ExitCode          *int           `json:"exit_code,omitempty"`
	Output            string         `json:"output"`
	LauncherError     bool           `json:"launcher_error"`
	Sandbox           *SandboxStatus `json:"sandbox,omitempty"`
	StartedAt         time.Time      `json:"started_at"`
	FinishedAt        time.Time      `json:"finished_at,omitempty"`
	cancelling        bool
	timingOut         bool
	// finishing claims the single terminal transition in
	// Runner.finish; guarded by Runner.mu like every other
	// Result field.
	finishing bool
	sandboxStatusFile string
	stdout            *lockedBuffer
	stderr            *lockedBuffer
}

// Snapshot returns a deep copy with only the public fields,
// safe to hand to a handler. Caller must hold Runner.mu (or own
// the Result outright): every Result field is guarded by that
// mutex, and copying outside it races finish/Cancel.
func (r *Result) Snapshot() *Result {
	if r == nil {
		return nil
	}
	out := *r
	out.cancelling = false
	out.timingOut = false
	out.finishing = false
	out.sandboxStatusFile = ""
	out.stdout = nil // live buffers stay with the runner, not snapshots
	out.stderr = nil
	if r.ExitCode != nil {
		code := *r.ExitCode
		out.ExitCode = &code
	}
	if r.Sandbox != nil {
		sb := *r.Sandbox
		sb.Enforced = append([]string(nil), r.Sandbox.Enforced...)
		sb.NotEnforced = append([]string(nil), r.Sandbox.NotEnforced...)
		out.Sandbox = &sb
	}
	return &out
}

// translateJob turns a job into the launcher's program
// plus arguments, and (for a shell command string) writes the
// script file the shell will run. It returns the script path to
// delete after the run, or "" when no file was written.
//
// A command string never becomes a shell -Command argument: for
// powershell it is written to a .ps1 file and run with -File, for
// cmd to a .bat file run with /c <file>. That keeps the launcher's
// ban on string-command switches (design doc section 1.7) true
// while powershell/cmd mode still works. The .ps1 gets one
// appended line, `exit $LASTEXITCODE`, so the process exit code
// reflects the last native command instead of always being 0.
// Direct mode takes program plus args and no command string.
func translateJob(job *Job) (program string, args []string, scriptPath string, err error) {
	if strings.TrimSpace(job.Command) != "" {
		switch job.Mode {
		case "powershell":
			scriptPath = filepath.Join(job.Cwd, "musebridge-job-"+job.ID+".ps1")
			content := "\ufeff[Console]::OutputEncoding=[Text.Encoding]::UTF8; $OutputEncoding=[Text.Encoding]::UTF8; chcp 65001 > $null\r\n" + job.Command + "\r\nexit $LASTEXITCODE\r\n"
			if werr := os.WriteFile(scriptPath, []byte(content), 0o600); werr != nil {
				return "", nil, "", fmt.Errorf("write job script: %w", werr)
			}
			program = "powershell.exe"
			args = []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath}
		case "cmd":
			scriptPath = filepath.Join(job.Cwd, "musebridge-job-"+job.ID+".bat")
			content := "@chcp 65001 > nul\r\n" + job.Command + "\r\n"
			if werr := os.WriteFile(scriptPath, []byte(content), 0o600); werr != nil {
				return "", nil, "", fmt.Errorf("write job script: %w", werr)
			}
			program = "cmd.exe"
			args = []string{"/d", "/c", scriptPath}
		default:
			return "", nil, "", fmt.Errorf("mode %q takes program plus args, not a command string", job.Mode)
		}
	} else {
		program = job.Program
		args = job.Args
	}
	if verr := ValidateInvocation(job.Root, job.Cwd, program, args); verr != nil {
		if scriptPath != "" {
			_ = os.Remove(scriptPath)
		}
		return "", nil, "", verr
	}
	return program, args, scriptPath, nil
}
