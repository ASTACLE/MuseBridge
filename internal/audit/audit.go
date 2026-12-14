// Package audit is the append-only audit log. Every token check,
// file write, command submission, progress report, blocked tool
// call, cancellation and token disable writes one JSON line: time,
// token id, operation, detail, result. The file is only ever
// appended to, never rewritten or deleted, and each line carries a
// hash chain (the previous line's hash is folded into the next
// line's hash), so rewriting or deleting a line is detectable by
// Verify. The local UI reads it through Logger.Tail.
package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// Op names written to the audit log. Keep them stable.
const (
	OpTokenAuth     = "token_auth"
	OpTokenAuthFail = "token_auth_fail"
	OpFileWrite     = "file_write"
	OpExecSubmit    = "exec_submit"
	OpExecStart     = "exec_start"
	OpExecEnd       = "exec_end"
	OpExecTimeout   = "exec_timeout"
	OpExecCancel    = "exec_cancel"
	OpReport        = "progress_report"
	OpToolBlocked   = "tool_blocked"
	OpTokenDisable  = "token_disable"
	OpTokenEnable   = "token_enable"
	OpTokenRevoke   = "token_revoke"
	OpMeshFile      = "mesh_file"
	OpMeshFolder    = "mesh_folder"
	OpMeshTask      = "mesh_task"
	OpMeshExec      = "mesh_exec"
	OpMeshApprove   = "mesh_approve"
	OpMeshPerms     = "mesh_perms"
	OpMeshRevoke    = "mesh_revoke"
	OpSigningKeys   = "signing_keys"
	OpPolicyAllow   = "policy_allow"
	OpPolicyAsk     = "policy_ask"
	OpPolicyDeny    = "policy_deny"
	OpApproval      = "approval"
	OpSecurity      = "security_event"
)

// Entry is one audit line. The structured fields (item 5) are
// omitempty so legacy lines stay byte-identical and Verify can
// tell which hash formula a line used.
type Entry struct {
	Time    string `json:"time"`
	TokenID string `json:"token_id"`
	Op      string `json:"op"`
	Detail  string `json:"detail"`
	Result  string `json:"result"`
	// Structured event fields: task/node/tool, redacted params,
	// policy verdict, duration. Security marks pinned anchors.
	TaskID     string `json:"task_id,omitempty"`
	NodeID     string `json:"node_id,omitempty"`
	Tool       string `json:"tool,omitempty"`
	Params     string `json:"params,omitempty"`
	Policy     string `json:"policy,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Security   bool   `json:"security,omitempty"`
	Prev       string `json:"prev"`
	Hash       string `json:"hash"`
}

// Event is the structured input for LogEvent.
type Event struct {
	TokenID, Op, Detail, Result string
	TaskID, NodeID, Tool        string
	Params, Policy              string
	DurationMs                  int64
	Security                    bool
}

var secretPattern = regexp.MustCompile(`(?i)(token|password|passwd|secret|api[_-]?key|authorization|bearer)\s*[:=]?\s*\S+`)

// RedactParams strips credential-looking values from audit params.
// The audit log must never become a secret store.
func RedactParams(s string) string {
	return secretPattern.ReplaceAllString(s, "$1=<redacted>")
}

// Logger appends entries to one file. The file is opened with
// O_APPEND, so a write can only add at the end; nothing in this
// package ever truncates or rewrites it.
type Logger struct {
	mu   sync.Mutex
	path string
	f    *os.File
	prev string
}

// New opens (creating) the audit file under dir and replays the
// existing chain head so a restart continues the chain instead of
// resetting it. A missing or empty file starts a fresh chain.
func New(dir string) (*Logger, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create audit dir: %w", err)
	}
	path := filepath.Join(dir, "audit.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open audit file: %w", err)
	}
	l := &Logger{path: path, f: f}
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		// Replay only the last line's hash: the chain head.
		lines := splitLines(data)
		if len(lines) > 0 {
			var last Entry
			if json.Unmarshal(lines[len(lines)-1], &last) == nil && last.Hash != "" {
				l.prev = last.Hash
			}
		}
	}
	return l, nil
}

func splitLines(data []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, b := range data {
		if b == '\n' {
			out = append(out, data[start:i])
			start = i + 1
		}
	}
	if start < len(data) {
		out = append(out, data[start:])
	}
	return out
}

// Tail returns the last n entries, oldest first. It only reads the
// file; the hash chain is untouched. A missing file means no entries.
// The local console's log page uses it (read-only: the log file is
// never rewritten through this path).
func (l *Logger) Tail(n int) ([]Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	data, err := os.ReadFile(l.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Entry{}, nil
		}
		return nil, fmt.Errorf("read audit file: %w", err)
	}
	if n <= 0 {
		n = 200
	}
	lines := splitLines(data)
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := make([]Entry, 0, len(lines))
	for _, line := range lines {
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// Path returns the audit file path (for the test to read back).
func (l *Logger) Path() string { return l.path }

// Close releases the file handle. The app never calls this (the log
// stays open for the life of the process); tests call it so their
// temp directories can be removed on Windows, where an open file
// cannot be deleted.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}

// Log appends one entry. Detail must never contain a token or PIN
// plaintext: callers pass ids and command summaries only.
func (l *Logger) Log(tokenID, op, detail, result string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := Entry{
		Time:    time.Now().UTC().Format(time.RFC3339),
		TokenID: tokenID,
		Op:      op,
		Detail:  detail,
		Result:  result,
		Prev:    l.prev,
	}
	e.Hash = hashEntry(e)
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	data = append(data, '\n')
	if _, err := l.f.Write(data); err != nil {
		return
	}
	l.prev = e.Hash
}

func hashEntry(e Entry) string {
	base := e.Prev + "|" + e.Time + "|" + e.TokenID + "|" + e.Op + "|" + e.Detail + "|" + e.Result
	if e.TaskID == "" && e.NodeID == "" && e.Tool == "" && e.Params == "" && e.Policy == "" && e.DurationMs == 0 && !e.Security {
		// Legacy line: original formula, so old chains verify.
		sum := sha256.Sum256([]byte(base))
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256([]byte(base + "|" + e.TaskID + "|" + e.NodeID + "|" + e.Tool + "|" + e.Params + "|" + e.Policy + "|" + fmt.Sprint(e.DurationMs) + "|" + fmt.Sprint(e.Security)))
	return hex.EncodeToString(sum[:])
}

// LogEvent appends one structured entry (params redacted here so
// no caller can accidentally log a credential).
func (l *Logger) LogEvent(ev Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := Entry{
		Time: time.Now().UTC().Format(time.RFC3339), TokenID: ev.TokenID,
		Op: ev.Op, Detail: ev.Detail, Result: ev.Result, TaskID: ev.TaskID,
		NodeID: ev.NodeID, Tool: ev.Tool, Params: RedactParams(ev.Params),
		Policy: ev.Policy, DurationMs: ev.DurationMs, Security: ev.Security,
		Prev: l.prev,
	}
	e.Hash = hashEntry(e)
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	data = append(data, '\n')
	if _, err := l.f.Write(data); err != nil {
		return
	}
	l.prev = e.Hash
}

// Verify replays the file and checks the hash chain: every line's
// stored hash must match its contents and every line's Prev must
// equal the previous line's hash. A rewritten or deleted line breaks
// the chain and Verify reports it.
func Verify(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read audit file: %w", err)
	}
	prev := ""
	for i, line := range splitLines(data) {
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			return fmt.Errorf("line %d: bad JSON: %w", i+1, err)
		}
		if e.Prev != prev {
			return fmt.Errorf("line %d: prev hash mismatch (line rewritten or deleted)", i+1)
		}
		if e.Hash != hashEntry(e) {
			return fmt.Errorf("line %d: hash mismatch (line rewritten)", i+1)
		}
		prev = e.Hash
	}
	return nil
}
