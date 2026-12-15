// Package audit is the append-only audit log. Every token check,
// file write, command submission, progress report, blocked tool
// call, cancellation and token disable writes one JSON line: time,
// token id, operation, detail, result. Each line carries a hash
// chain (the previous line's hash is folded into the next line's
// hash), so rewriting or deleting a line inside the retained
// window is detectable by Verify. The local UI reads it through
// Logger.Tail.
//
// Retention is bounded: when audit.log reaches maxLogBytes it is
// rotated to audit.log.1, older copies shift up, and anything past
// keepLogFiles rotated copies is deleted. The first line of a
// fresh file after rotation is an OpRotate marker whose Prev is
// the last hash of the rotated file, so the chain continues across
// files and Verify can replay the retained set oldest-to-newest.
// Without this bound an unauthenticated request flood (one audit
// line per failed auth, before the fix) grew the file until the
// disk filled, and Tail/New/Verify read the whole file into
// memory. Reads are now streaming or backwards-chunked.
package audit

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"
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
	// OpRotate marks the first line of a fresh file after size
	// rotation; its Prev anchors to the rotated file's last hash.
	OpRotate = "audit_rotate"
)

// Retention bounds. Total audit disk use is at most
// (keepLogFiles+1) files of roughly maxLogBytes each (a file may
// overshoot by one entry, and entries are size-capped below). A
// legacy pre-rotation file larger than maxLogBytes is rotated
// as-is on startup and ages out through the same count bound.
const (
	maxLogBytes  = 8 << 20 // 8 MiB per file
	keepLogFiles = 4       // audit.log.1 .. audit.log.4

	// maxFieldBytes caps Detail/Params per entry so one caller
	// (e.g. an auth failure carrying a multi-kilobyte URL path)
	// cannot make individual lines unbounded.
	maxFieldBytes = 4096

	// tailChunkBytes is the backwards-read chunk size for Tail
	// and chain-head replay: reads stop once enough lines are
	// collected instead of loading the whole file.
	tailChunkBytes = 64 << 10

	// maxTailEntries bounds Tail's result allocation.
	maxTailEntries = 1_000_000

	// maxTailOpsScanLines bounds how far back TailOps scans in
	// ONE file looking for matching ops. TailOps holds the log
	// mutex while scanning (blocking Log appends) and the
	// dashboard polls it every 15s; an unbounded window let a
	// file full of token_auth noise force a full-file JSON scan
	// per poll. Matches older than this many lines in a file
	// are simply not returned (history view, not a record of
	// truth — Verify still replays everything).
	maxTailOpsScanLines = 16_384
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

// Logger appends entries to audit.log under a directory, rotating
// by size. All methods are safe for concurrent use.
type Logger struct {
	mu        sync.Mutex
	path      string
	f         *os.File
	prev      string
	size      int64
	maxBytes  int64
	keep      int
	rotateErr time.Time // last failed rotation; retries are throttled
}

// New opens (creating) the audit file under dir and replays the
// existing chain head so a restart continues the chain instead of
// resetting it. A missing or empty file starts a fresh chain. An
// existing file already at the size bound (e.g. a legacy
// pre-rotation log) is rotated immediately.
func New(dir string) (*Logger, error) {
	return newWithLimits(dir, maxLogBytes, keepLogFiles)
}

func newWithLimits(dir string, maxBytes int64, keep int) (*Logger, error) {
	if maxBytes <= 0 {
		maxBytes = maxLogBytes
	}
	if keep < 0 {
		keep = 0
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create audit dir: %w", err)
	}
	path := filepath.Join(dir, "audit.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open audit file: %w", err)
	}
	l := &Logger{path: path, f: f, maxBytes: maxBytes, keep: keep}
	if info, err := f.Stat(); err == nil {
		l.size = info.Size()
	}
	// Chain head from the tail of the current file only. If the
	// current file is empty (crash between rename and recreate,
	// or just rotated), the head is the rotated file's last hash.
	l.prev = lastHash(path)
	if l.prev == "" {
		l.prev = lastHash(path + ".1")
	}
	if l.size >= l.maxBytes {
		l.rotateLocked()
	}
	return l, nil
}

// lastHash returns the Hash of the last parseable entry in path,
// reading only the file's tail. "" when there is none.
func lastHash(path string) string {
	lines, err := readLastLines(path, 8)
	if err != nil {
		return ""
	}
	for i := len(lines) - 1; i >= 0; i-- {
		var e Entry
		if json.Unmarshal(lines[i], &e) == nil && e.Hash != "" {
			return e.Hash
		}
	}
	return ""
}

// readLastLines returns up to need complete lines from the end of
// path, oldest first, reading backwards in tailChunkBytes chunks
// and stopping as soon as enough lines are collected. A final
// line without a trailing newline (crash mid-write) is included
// as-is; callers skip it if it does not parse.
func readLastLines(path string, need int) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		// A directory where the log file belongs is corruption,
		// not an empty log. On Windows a directory reports
		// Size()==0, so the empty-file shortcut below silently
		// swallowed it and Tail/TailOps reported "no history"
		// (the dashboard showed 还没有运行记录 instead of its
		// error state); on Linux ReadAt failed with EISDIR and
		// the error surfaced, hiding the bug from Linux tests.
		return nil, fmt.Errorf("%s is a directory, not an audit log file", path)
	}
	size := info.Size()
	if size == 0 || need <= 0 {
		return nil, nil
	}
	var chunks [][]byte
	newlines := 0
	pos := size
	// need+1 newlines guarantee `need` complete lines plus the
	// partial fragment before them (dropped below), unless the
	// start of file is reached first.
	for pos > 0 && newlines <= need {
		n := int64(tailChunkBytes)
		if n > pos {
			n = pos
		}
		pos -= n
		b := make([]byte, n)
		if _, err := f.ReadAt(b, pos); err != nil {
			return nil, err
		}
		newlines += bytes.Count(b, []byte{'\n'})
		chunks = append(chunks, b)
	}
	buf := make([]byte, 0, size-pos)
	for i := len(chunks) - 1; i >= 0; i-- {
		buf = append(buf, chunks[i]...)
	}
	lines := splitLines(buf)
	if pos > 0 && len(lines) > 0 {
		lines = lines[1:] // partial line at the chunk boundary
	}
	if len(lines) > need {
		lines = lines[len(lines)-need:]
	}
	return lines, nil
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

// rotatedPath returns the i-th rotated sibling (i>=1).
func (l *Logger) rotatedPath(i int) string {
	return fmt.Sprintf("%s.%d", l.path, i)
}

// Tail returns the last n entries, oldest first, spanning rotated
// files when the current file holds fewer than n. It reads
// backwards in chunks and stops once n lines are collected; it
// never loads a whole file. A missing file means no entries.
func (l *Logger) Tail(n int) ([]Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 {
		n = 200
	}
	if n > maxTailEntries {
		n = maxTailEntries
	}
	var segments [][][]byte // newest file first
	need := n
	for i := 0; i <= l.keep && need > 0; i++ {
		path := l.path
		if i > 0 {
			path = l.rotatedPath(i)
		}
		lines, err := readLastLines(path, need)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read audit file: %w", err)
		}
		if len(lines) == 0 {
			continue
		}
		segments = append(segments, lines)
		need -= len(lines)
	}
	out := make([]Entry, 0, n-need)
	for i := len(segments) - 1; i >= 0; i-- {
		for _, line := range segments[i] {
			if len(line) == 0 {
				continue
			}
			var e Entry
			if err := json.Unmarshal(line, &e); err != nil {
				continue
			}
			out = append(out, e)
		}
	}
	return out, nil
}

// TailOps returns the last n entries whose Op is in ops, oldest
// first, spanning rotated files like Tail. The filter runs BEFORE
// the limit: high-frequency ops (token_auth is written on every
// authenticated call) must not bury the rare ops a caller is
// looking for, which is what Tail(limit)-then-filter did — a few
// hundred auth lines after the last exec made exec history look
// empty. Scanning grows the backwards window per file until n
// matches are found, the file is exhausted, or the per-file scan
// cap (maxTailOpsScanLines) is hit — bounded work per call even
// under auth-noise floods, since the scan holds the log mutex.
func (l *Logger) TailOps(n int, ops ...string) ([]Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 {
		n = 200
	}
	if n > maxTailEntries {
		n = maxTailEntries
	}
	want := make(map[string]bool, len(ops))
	for _, op := range ops {
		want[op] = true
	}
	var segments [][]Entry // newest file first
	need := n
	for i := 0; i <= l.keep && need > 0; i++ {
		path := l.path
		if i > 0 {
			path = l.rotatedPath(i)
		}
		matches, err := tailOpsInFile(path, need, want)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read audit file: %w", err)
		}
		if len(matches) == 0 {
			continue
		}
		segments = append(segments, matches)
		need -= len(matches)
	}
	out := make([]Entry, 0, n-need)
	for i := len(segments) - 1; i >= 0; i-- {
		out = append(out, segments[i]...)
	}
	return out, nil
}

// tailOpsInFile returns the newest up-to-need matching entries in
// one file, oldest first. The read window doubles until enough
// matches are inside it or the whole file has been read
// (readLastLines returns fewer lines than asked at file start).
func tailOpsInFile(path string, need int, want map[string]bool) ([]Entry, error) {
	window := 512
	for {
		lines, err := readLastLines(path, window)
		if err != nil {
			return nil, err
		}
		var matches []Entry
		for _, line := range lines {
			if len(line) == 0 {
				continue
			}
			var e Entry
			if err := json.Unmarshal(line, &e); err != nil {
				continue
			}
			if want[e.Op] {
				matches = append(matches, e)
			}
		}
		if len(matches) >= need {
			return matches[len(matches)-need:], nil
		}
		if len(lines) < window || window >= maxTailOpsScanLines {
			return matches, nil
		}
		window *= 4
		if window > maxTailOpsScanLines {
			window = maxTailOpsScanLines
		}
	}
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
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// Log appends one entry. Detail must never contain a token or PIN
// plaintext: callers pass ids and command summaries only.
func (l *Logger) Log(tokenID, op, detail, result string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.appendLocked(Entry{TokenID: tokenID, Op: op, Detail: detail, Result: result})
}

// LogEvent appends one structured entry (params redacted here so
// no caller can accidentally log a credential).
func (l *Logger) LogEvent(ev Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.appendLocked(Entry{
		TokenID: ev.TokenID, Op: ev.Op, Detail: ev.Detail, Result: ev.Result,
		TaskID: ev.TaskID, NodeID: ev.NodeID, Tool: ev.Tool,
		Params: RedactParams(ev.Params), Policy: ev.Policy,
		DurationMs: ev.DurationMs, Security: ev.Security,
	})
}

// appendLocked stamps, chains and writes one entry, rotating
// first when the current file is at the size bound. Write errors
// are swallowed by design (audit must not break the operation it
// records); the chain head only advances on a successful write.
func (l *Logger) appendLocked(e Entry) {
	if l.f == nil {
		// Rotation failure may have left no handle; retry reopen
		// (throttled) instead of silently dying until restart.
		if time.Since(l.rotateErr) < time.Minute && !l.rotateErr.IsZero() {
			return
		}
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			l.rotateErr = time.Now()
			return
		}
		l.f = f
		if info, err := f.Stat(); err == nil {
			l.size = info.Size()
		}
	}
	if l.size >= l.maxBytes {
		l.rotateLocked()
		if l.f == nil {
			return
		}
	}
	e.Time = time.Now().UTC().Format(time.RFC3339)
	e.Detail = capField(e.Detail)
	e.Tool = capField(e.Tool)
	e.TaskID = capField(e.TaskID)
	e.NodeID = capField(e.NodeID)
	e.Params = capField(e.Params)
	e.Prev = l.prev
	e.Hash = hashEntry(e)
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	data = append(data, '\n')
	if _, err := l.f.Write(data); err != nil {
		return
	}
	l.size += int64(len(data))
	l.prev = e.Hash
}

// capField bounds one free-text field and guarantees valid UTF-8
// (invalid bytes would be replaced by encoding/json, which would
// break the hash chain on Verify).
func capField(s string) string {
	if len(s) > maxFieldBytes {
		s = s[:maxFieldBytes]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…(truncated)"
		return s
	}
	if !utf8.ValidString(s) {
		s = string([]rune(s)) // invalid bytes become U+FFFD
	}
	return s
}

// rotateLocked shifts audit.log -> audit.log.1 -> ... deleting
// past the keep bound, opens a fresh audit.log and writes the
// OpRotate anchor marker chaining to the rotated file's head.
// Best effort: on failure it reopens the original file for append
// and throttles retries, so a transient rename failure (e.g. a
// scanner holding the file on Windows) neither loses the log nor
// retries on every entry.
func (l *Logger) rotateLocked() {
	if time.Since(l.rotateErr) < time.Minute && !l.rotateErr.IsZero() {
		return
	}
	_ = l.f.Close()
	l.f = nil
	fail := func() {
		l.rotateErr = time.Now()
		if f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			l.f = f
			if info, err := f.Stat(); err == nil {
				l.size = info.Size()
			}
		}
	}
	for i := l.keep - 1; i >= 1; i-- {
		src, dst := l.rotatedPath(i), l.rotatedPath(i+1)
		if _, err := os.Stat(src); err == nil {
			if err := os.Rename(src, dst); err != nil {
				fail()
				return
			}
		}
	}
	if l.keep >= 1 {
		if err := os.Rename(l.path, l.rotatedPath(1)); err != nil {
			fail()
			return
		}
	} else {
		if err := os.Remove(l.path); err != nil && !os.IsNotExist(err) {
			fail()
			return
		}
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fail()
		return
	}
	l.f = f
	l.size = 0
	l.rotateErr = time.Time{}
	marker := Entry{
		Time:    time.Now().UTC().Format(time.RFC3339),
		TokenID: "system",
		Op:      OpRotate,
		Detail:  fmt.Sprintf("audit log rotated at %d bytes; keeping %d rotated file(s)", l.maxBytes, l.keep),
		Result:  "ok",
		Prev:    l.prev,
	}
	marker.Hash = hashEntry(marker)
	if data, err := json.Marshal(marker); err == nil {
		data = append(data, '\n')
		if _, err := l.f.Write(data); err == nil {
			l.size += int64(len(data))
			l.prev = marker.Hash
		}
	}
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

// Verify replays the retained audit files oldest-to-newest
// (rotated siblings of path when path is audit.log) and checks
// the hash chain: every line's stored hash must match its
// contents and every line's Prev must equal the previous line's
// hash, across file boundaries. The very first retained line may
// anchor to a rotated-away predecessor only when it is an
// OpRotate marker; a genesis file must start with Prev="". A
// rewritten or deleted line inside the retained window breaks
// the chain and Verify reports it. Streaming: memory use is one
// line, not the whole log.
func Verify(path string) error {
	paths := verifyPaths(path)
	if len(paths) == 0 {
		// Surface the real open error (missing file etc.).
		f, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("read audit file: %w", err)
		}
		_ = f.Close()
		return nil
	}
	prev := ""
	first := true
	lineNo := 0
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return fmt.Errorf("read audit file: %w", err)
		}
		if info, err := f.Stat(); err == nil && info.IsDir() {
			// Same trap as readLastLines: a directory in place
			// of the log must fail verification, never replay
			// as an empty, valid chain.
			_ = f.Close()
			return fmt.Errorf("read audit file: %s is a directory, not an audit log file", p)
		}
		r := bufio.NewReader(f)
		for {
			raw, rerr := r.ReadBytes('\n')
			line := bytes.TrimSpace(raw)
			if len(line) > 0 {
				lineNo++
				var e Entry
				if err := json.Unmarshal(line, &e); err != nil {
					_ = f.Close()
					return fmt.Errorf("%s line %d: bad JSON: %w", filepath.Base(p), lineNo, err)
				}
				if first {
					if e.Prev != "" && e.Op != OpRotate {
						_ = f.Close()
						return fmt.Errorf("%s line %d: prev hash mismatch (line rewritten or deleted)", filepath.Base(p), lineNo)
					}
				} else if e.Prev != prev {
					_ = f.Close()
					return fmt.Errorf("%s line %d: prev hash mismatch (line rewritten or deleted)", filepath.Base(p), lineNo)
				}
				if e.Hash != hashEntry(e) {
					_ = f.Close()
					return fmt.Errorf("%s line %d: hash mismatch (line rewritten)", filepath.Base(p), lineNo)
				}
				prev = e.Hash
				first = false
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				_ = f.Close()
				return fmt.Errorf("read audit file: %w", rerr)
			}
		}
		_ = f.Close()
	}
	return nil
}

// verifyPaths lists the retained files for path oldest first:
// audit.log.N .. audit.log.1, audit.log (existing ones only).
// A non-audit.log path verifies alone.
func verifyPaths(path string) []string {
	if filepath.Base(path) != "audit.log" {
		if _, err := os.Stat(path); err != nil {
			return nil
		}
		return []string{path}
	}
	var rotated []string
	for i := 1; i <= 64; i++ {
		p := fmt.Sprintf("%s.%d", path, i)
		if _, err := os.Stat(p); err == nil {
			rotated = append(rotated, p)
		}
	}
	paths := make([]string, 0, len(rotated)+1)
	for i := len(rotated) - 1; i >= 0; i-- {
		paths = append(paths, rotated[i])
	}
	if _, err := os.Stat(path); err == nil {
		paths = append(paths, path)
	}
	return paths
}
