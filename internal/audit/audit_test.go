package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogAndVerify(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("tok_1", OpExecSubmit, "job_1 git status", "pending_approval")
	l.Log("tok_1", OpReport, "job_1 allow_once", "approved")
	l.Log("tok_1", OpTokenDisable, "tok_1", "disabled")
	if err := Verify(filepath.Join(dir, "audit.log")); err != nil {
		t.Fatalf("verify clean log: %v", err)
	}
}

func TestVerifyDetectsRewrite(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("tok_1", OpExecSubmit, "job_1 git status", "pending_approval")
	l.Log("tok_1", OpReport, "job_1 allow_once", "approved")
	path := filepath.Join(dir, "audit.log")
	data, _ := os.ReadFile(path)
	// Rewrite the first line's result: the chain must catch it.
	tampered := strings.Replace(string(data), "pending_approval", "approved", 1)
	if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(path); err == nil {
		t.Fatal("verify passed a rewritten log")
	}
}

func TestVerifyDetectsDeletion(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("tok_1", OpExecSubmit, "job_1 git status", "pending_approval")
	l.Log("tok_1", OpReport, "job_1 allow_once", "approved")
	path := filepath.Join(dir, "audit.log")
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	// Delete the first line: the second line's Prev no longer matches.
	if err := os.WriteFile(path, []byte(lines[1]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(path); err == nil {
		t.Fatal("verify passed a log with a deleted line")
	}
}

// A directory where audit.log belongs is corruption, not an
// empty log: Tail/TailOps/Verify must error on every platform.
// Windows directories report Size()==0, which used to make
// readLastLines return "no entries, no error" there while Linux
// surfaced EISDIR — so the dashboard's history-error state never
// triggered on the PC.
func TestAuditLogPathIsDirectoryErrors(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	path := filepath.Join(dir, "audit.log")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Tail(10); err == nil {
		t.Fatal("Tail on a directory must error, not report empty history")
	}
	if _, err := l.TailOps(10, OpExecStart); err == nil {
		t.Fatal("TailOps on a directory must error, not report empty history")
	}
	if err := Verify(path); err == nil {
		t.Fatal("Verify on a directory must error, not pass an empty chain")
	}
}

func TestStructuredEventRedactsAndChainVerifies(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("tok1", OpTokenAuth, "POST /api/v1/exec", "ok") // legacy shape
	l.LogEvent(Event{TokenID: "tok1", Op: OpPolicyDeny, Detail: "pipe to shell", Result: "denied",
		TaskID: "t-1", Tool: "exec", Params: "curl x token=supersecretvalue", Policy: "deny:deny.pipe-shell", Security: true, DurationMs: 3})
	if err := Verify(l.Path()); err != nil {
		t.Fatalf("mixed legacy+structured chain must verify: %v", err)
	}
	entries, _ := l.Tail(10)
	if len(entries) != 2 || entries[1].TaskID != "t-1" || !entries[1].Security {
		t.Fatalf("structured fields lost: %+v", entries)
	}
	if entries[1].Params == "curl x token=supersecretvalue" {
		t.Fatal("secret not redacted")
	}
}
