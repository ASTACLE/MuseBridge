package exec

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"golang.org/x/text/encoding/simplifiedchinese"
	"unicode/utf8"
)

// maxOutputBytes caps one job's stored output (stdout plus stderr).
// A job that prints more is truncated with a note; the cap keeps a
// runaway command from eating the gateway's memory.
const maxOutputBytes = 1 << 20

// maxResults caps remembered job results. Terminal results past
// the cap are evicted oldest-first; running jobs are never
// evicted, so the map may exceed the cap only while that many
// jobs are genuinely in flight.
const maxResults = 100

// Runner starts approved jobs and remembers their results. It
// holds one launcher process per running job; killing the launcher
// closes the Job Object handle, which kills the whole tree.
type Runner struct {
	mu           sync.Mutex
	results      map[string]*Result
	cmds         map[string]*exec.Cmd
	launcherPath string
	launcherHash string
	audit        *audit.Logger
	notify       func()
}

// NewRunner records the launcher binary's SHA-256 at startup. The
// hash is re-checked before every run: a launcher that changed
// after the gateway started is refused, never silently run.
func NewRunner(launcherPath string, aud *audit.Logger, notify func()) *Runner {
	r := &Runner{
		results:      map[string]*Result{},
		cmds:         map[string]*exec.Cmd{},
		launcherPath: launcherPath,
		audit:        aud,
		notify:       notify,
	}
	if data, err := os.ReadFile(launcherPath); err == nil {
		sum := sha256.Sum256(data)
		r.launcherHash = hex.EncodeToString(sum[:])
	}
	return r
}

// LauncherHash returns the SHA-256 recorded at startup ("" when the
// launcher was missing at startup).
func (r *Runner) LauncherHash() string { return r.launcherHash }

// RunnerAvailable reports whether an execution may start: the
// launcher binary must exist and still match the hash recorded at
// startup. Anything else is a refusal, never a bare run.
func (r *Runner) RunnerAvailable() (bool, string) {
	data, err := os.ReadFile(r.launcherPath)
	if err != nil {
		return false, "launcher is missing"
	}
	if r.launcherHash == "" {
		return false, "launcher was missing when the gateway started"
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != r.launcherHash {
		return false, "launcher changed since the gateway started"
	}
	return true, ""
}

// Start begins an approved job. It returns an error only when the
// job could not be started at all (launcher unavailable, bad
// arguments, launcher spawn failure); the failure is also recorded
// as the job's result, so a query sees it.
func (r *Runner) Start(job *Job) error {
	r.mu.Lock()
	if _, exists := r.results[job.ID]; exists {
		r.mu.Unlock()
		return nil
	}
	res := &Result{JobID: job.ID, Status: StatusRunning, StartedAt: time.Now().UTC()}
	r.results[job.ID] = res
	r.mu.Unlock()

	// fail records a job that could not be started at all. A
	// cancel that arrived while the job was still being set up
	// (before the launcher existed) is reported as cancelled,
	// not failed, so the cancel answer and the job view agree.
	fail := func(msg string) error {
		r.mu.Lock()
		cancelled := res.cancelling
		r.mu.Unlock()
		if cancelled {
			r.finish(job, res, StatusCancelled, nil, msg, false)
		} else {
			r.finish(job, res, StatusFailed, nil, msg, false)
		}
		return errors.New(msg)
	}

	if ok, why := r.RunnerAvailable(); !ok {
		if r.audit != nil {
			r.audit.Log(job.TokenID, audit.OpExecSubmit, "job "+job.ID+" refused: "+why, "refused")
		}
		return fail("launcher unavailable: " + why)
	}
	program, args, scriptPath, err := translateJob(job)
	if err != nil {
		return fail(err.Error())
	}
	statusFile := ""
	argv := []string{"--root", job.Root, "--cwd", job.Cwd}
	if job.Sandbox {
		if f, ferr := os.CreateTemp("", "mb-sandbox-*.json"); ferr == nil {
			statusFile = f.Name()
			_ = f.Close()
		}
		argv = append(argv, "--sandbox", "--net-allow", strings.Join(job.NetAllow, ","), "--sandbox-status", statusFile)
	}
	argv = append(argv, "--", program)
	argv = append(argv, args...)
	cmd := exec.Command(r.launcherPath, argv...)
	procwin.Hide(cmd) // launcher is a console exe; without this every job flashes a black window
	cmd.Dir = job.Cwd
	outBuf := &lockedBuffer{}
	errBuf := &lockedBuffer{}
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf
	// Every Result field is guarded by r.mu: Get/Cancel/finish
	// read these under the lock, so publishing them outside it
	// raced a concurrent poll of the just-started job.
	r.mu.Lock()
	res.sandboxStatusFile = statusFile
	res.stdout = outBuf
	res.stderr = errBuf
	r.mu.Unlock()
	if err := cmd.Start(); err != nil {
		if scriptPath != "" {
			_ = os.Remove(scriptPath)
		}
		return fail("start launcher: " + err.Error())
	}
	r.mu.Lock()
	r.cmds[job.ID] = cmd
	// A cancel that arrived before the launcher existed asked
	// for this job to die: kill it now that there is a process
	// to kill; wait() records it as cancelled.
	cancelled := res.cancelling
	r.mu.Unlock()
	if cancelled {
		_ = cmd.Process.Kill()
	}
	if r.audit != nil {
		r.audit.Log(job.TokenID, audit.OpExecStart,
			fmt.Sprintf("job %s %s", job.ID, jobSummary(job)), "started")
	}
	go r.wait(job, res, cmd, outBuf, errBuf, scriptPath)
	return nil
}

// jobSummary is the audit-safe command text: the first 120
// characters of the command or program plus args.
func jobSummary(job *Job) string {
	text := job.Command
	if text == "" {
		text = job.Program
		if len(job.Args) > 0 {
			text += " " + joinArgs(job.Args)
		}
	}
	if len(text) > 120 {
		text = text[:120] + "..."
	}
	return text
}

func joinArgs(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}

// wait watches one launcher process to its end and records the
// result: done (exit 0), failed (any other exit, or the launcher
// failing), cancelled (Cancel asked for it), or timeout (the job's
// timeout_sec ran out). Killing the launcher is what kills the
// tree — the launcher's death closes the Job Object handle.
func (r *Runner) wait(job *Job, res *Result, cmd *exec.Cmd, stdout, stderr *lockedBuffer, scriptPath string) {
	defer func() {
		if scriptPath != "" {
			_ = os.Remove(scriptPath)
		}
	}()
	timeout := time.Duration(job.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	timer := time.NewTimer(timeout)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timedOut := false
	select {
	case waitErr := <-done:
		_ = waitErr // exit code read from ProcessState below
		timer.Stop()
	case <-timer.C:
		r.mu.Lock()
		res.timingOut = true
		r.mu.Unlock()
		_ = cmd.Process.Kill()
		waitErr := <-done // killed; wait error expected
		_ = waitErr
		timedOut = true
	}
	code := cmd.ProcessState.ExitCode()
	out := combineOutput(stdout.String(), stderr.String())
	r.mu.Lock()
	cancelled := res.cancelling
	r.mu.Unlock()
	switch {
	case timedOut:
		r.finish(job, res, StatusTimeout, nil, out, false)
		if r.audit != nil {
			r.audit.Log(job.TokenID, audit.OpExecTimeout,
				fmt.Sprintf("job %s timed out after %ds", job.ID, job.TimeoutSec), "timeout")
		}
	case cancelled:
		r.finish(job, res, StatusCancelled, nil, out, false)
		if r.audit != nil {
			r.audit.Log(job.TokenID, audit.OpExecCancel, "job "+job.ID, "cancelled")
		}
	case code == 0:
		r.finish(job, res, StatusDone, &code, out, false)
		if r.audit != nil {
			r.audit.Log(job.TokenID, audit.OpExecEnd,
				fmt.Sprintf("job %s exit 0", job.ID), "done")
		}
	default:
		failed := LauncherFailed(code, stderr.String())
		r.finish(job, res, StatusFailed, &code, out, failed)
		if r.audit != nil {
			result := "failed"
			if failed {
				result = "launcher_error"
			}
			r.audit.Log(job.TokenID, audit.OpExecEnd,
				fmt.Sprintf("job %s exit %d", job.ID, code), result)
		}
	}
}

// finish records a terminal result, drops the process handle and
// the live output buffers (the recorded Output string is the
// copy that stays), evicts old terminal results past maxResults,
// and wakes pollers so a waiting caller sees the job finish.
func (r *Runner) finish(job *Job, res *Result, status string, code *int, output string, launcherError bool) {
	// Claim the single terminal transition and the sandbox
	// status file under the lock; the file read itself happens
	// outside so Get/Cancel never block behind disk IO, and the
	// Sandbox assignment lands in the same locked section as
	// the terminal status (previously it was written before the
	// lock, racing a concurrent Get snapshot).
	r.mu.Lock()
	if res.finishing || IsTerminal(res.Status) {
		r.mu.Unlock()
		return
	}
	res.finishing = true
	statusFile := res.sandboxStatusFile
	res.sandboxStatusFile = ""
	r.mu.Unlock()
	var sandbox *SandboxStatus
	if statusFile != "" {
		if st, ok := ReadSandboxStatus(statusFile); ok {
			stCopy := st
			sandbox = &stCopy
		}
		_ = os.Remove(statusFile)
	}
	r.mu.Lock()
	res.Status = status
	res.ExitCode = code
	res.Output = output
	res.LauncherError = launcherError
	res.Sandbox = sandbox
	res.FinishedAt = time.Now().UTC()
	res.stdout = nil
	res.stderr = nil
	delete(r.cmds, job.ID)
	r.pruneLocked()
	notify := r.notify
	r.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// pruneLocked evicts oldest terminal results while more than
// maxResults results are remembered. Caller holds mu.
func (r *Runner) pruneLocked() {
	if len(r.results) <= maxResults {
		return
	}
	var terminal []*Result
	for _, res := range r.results {
		if IsTerminal(res.Status) {
			terminal = append(terminal, res)
		}
	}
	sort.Slice(terminal, func(i, j int) bool {
		if !terminal[i].FinishedAt.Equal(terminal[j].FinishedAt) {
			return terminal[i].FinishedAt.Before(terminal[j].FinishedAt)
		}
		return terminal[i].StartedAt.Before(terminal[j].StartedAt)
	})
	for _, res := range terminal {
		if len(r.results) <= maxResults {
			break
		}
		delete(r.results, res.JobID)
	}
}

// combineOutput joins stdout and stderr, capped at maxOutputBytes.
// decodeOutput returns s as UTF-8. PowerShell/cmd on a Chinese
// Windows emit GBK unless forced to UTF-8; if the bytes are not
// valid UTF-8, decode them as GBK instead of showing mojibake.
func decodeOutput(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	if out, err := simplifiedchinese.GBK.NewDecoder().String(s); err == nil {
		return out
	}
	return s
}

func combineOutput(stdout, stderr string) string {
	stdout, stderr = decodeOutput(stdout), decodeOutput(stderr)
	out := stdout
	if stderr != "" {
		out += stderr
	}
	if len(out) > maxOutputBytes {
		// Keep the tail, same as lockedBuffer: stderr at the end
		// is usually the part that explains the failure.
		out = truncationMarker + out[len(out)-(maxOutputBytes-len(truncationMarker)):]
	}
	return out
}

// Get returns a snapshot of one job's result, or nil. While a
// job runs, the snapshot's Output is the output so far, read
// live from the stdout/stderr buffers; a finished job's Output
// is the full output recorded by finish.
func (r *Runner) Get(id string) *Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	res := r.results[id]
	if res == nil {
		return nil
	}
	snap := res.Snapshot()
	if snap.Status == StatusRunning && res.stdout != nil {
		snap.Output = combineOutput(res.stdout.String(), res.stderr.String())
	}
	return snap
}

// WaitTerminal blocks until the job reaches a terminal status or
// the timeout passes, and returns the latest snapshot (nil when
// the job does not exist).
func (r *Runner) WaitTerminal(id string, timeout time.Duration) *Result {
	deadline := time.Now().Add(timeout)
	for {
		if res := r.Get(id); res != nil {
			if IsTerminal(res.Status) {
				return res
			}
			if time.Now().After(deadline) {
				return res
			}
		} else {
			return nil
		}
		left := time.Until(deadline)
		if left > 100*time.Millisecond {
			left = 100 * time.Millisecond
		}
		if left <= 0 {
			return r.Get(id)
		}
		time.Sleep(left)
	}
}

// Cancel kills a running job's launcher; the Job Object then kills
// the whole tree. It reports whether a running job was found. A
// cancel that arrives before the launcher process exists is still
// recorded: Start kills the launcher as soon as it registers, so
// the cancel is never lost in the gap between "running" and spawn.
func (r *Runner) Cancel(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, ok := r.results[id]
	if !ok || res.Status != StatusRunning {
		return false
	}
	res.cancelling = true
	cmd := r.cmds[id]
	if cmd == nil || cmd.Process == nil {
		return true
	}
	_ = cmd.Process.Kill()
	return true
}

// lockedBuffer collects one output stream, safe for concurrent
// writes from the launcher's stdout/stderr pipes. It is capped
// at maxOutputBytes keeping the TAIL (the end of a runaway log
// is what diagnoses it): bytes past the cap drop the oldest
// data, never block or short-write the child, and String marks
// the truncation. Without the cap a job printing gigabytes grew
// gateway memory without bound until it finished.
type lockedBuffer struct {
	mu        sync.Mutex
	data      []byte
	dropped   int64
	truncated bool
}

// truncationMarker prefixes String output once bytes were dropped;
// the data cap leaves room for it so String stays within
// maxOutputBytes.
const truncationMarker = "[output truncated: earlier output dropped, showing tail]\n"

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	dataCap := maxOutputBytes - len(truncationMarker)
	if len(p) >= dataCap {
		// One write bigger than the whole cap: keep only its tail.
		b.dropped += int64(len(b.data)) + int64(len(p)-dataCap)
		b.data = append(b.data[:0], p[len(p)-dataCap:]...)
		b.truncated = true
		return len(p), nil
	}
	if over := len(b.data) + len(p) - dataCap; over > 0 {
		b.dropped += int64(over)
		b.truncated = true
		// Shift the tail down in place; append then re-slices
		// would keep the dropped prefix alive in the array.
		copy(b.data, b.data[over:])
		b.data = b.data[:len(b.data)-over]
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.truncated {
		return truncationMarker + string(b.data)
	}
	return string(b.data)
}
