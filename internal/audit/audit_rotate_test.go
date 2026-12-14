package audit

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Rotation must bound disk use: after many entries only
// audit.log + keep rotated files exist, each near the size cap,
// and the hash chain verifies across file boundaries.
func TestRotationBoundsFilesAndChainVerifies(t *testing.T) {
	dir := t.TempDir()
	l, err := newWithLimits(dir, 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for i := 0; i < 200; i++ {
		l.Log("tok1", OpExecSubmit, fmt.Sprintf("seq-%d", i), "ok")
	}
	for _, name := range []string{"audit.log", "audit.log.1", "audit.log.2"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s missing after rotation: %v", name, err)
		}
		// One entry of overshoot past the cap is allowed.
		if info.Size() > 1024+512 {
			t.Fatalf("%s size %d exceeds rotation bound", name, info.Size())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "audit.log.3")); !os.IsNotExist(err) {
		t.Fatalf("audit.log.3 must be rotated away, stat err=%v", err)
	}
	if err := Verify(l.Path()); err != nil {
		t.Fatalf("verify across rotated files: %v", err)
	}
	// Tail spans rotated files and stays in order, ending at the
	// newest entry.
	entries, err := l.Tail(100000)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []int
	for _, e := range entries {
		if strings.HasPrefix(e.Detail, "seq-") {
			n, _ := strconv.Atoi(strings.TrimPrefix(e.Detail, "seq-"))
			seqs = append(seqs, n)
		}
	}
	if len(seqs) == 0 || seqs[len(seqs)-1] != 199 {
		t.Fatalf("tail must end at seq-199, got %v", seqs)
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			t.Fatalf("retained seqs not consecutive/in order: %v", seqs)
		}
	}
	if len(seqs) >= 200 {
		t.Fatalf("old entries must rotate away, retained all %d", len(seqs))
	}
	// Small Tail returns exactly the newest entries.
	last, err := l.Tail(3)
	if err != nil {
		t.Fatal(err)
	}
	if len(last) != 3 || last[2].Detail != "seq-199" {
		t.Fatalf("Tail(3) wrong: %+v", last)
	}
}

// Restart after rotation continues the chain from the tail of
// the current file (not a whole-file replay).
func TestReopenAfterRotationContinuesChain(t *testing.T) {
	dir := t.TempDir()
	l, err := newWithLimits(dir, 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		l.Log("tok1", OpReport, fmt.Sprintf("seq-%d", i), "ok")
	}
	l.Close()
	l2, err := newWithLimits(dir, 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	l2.Log("tok1", OpReport, "after-restart", "ok")
	if err := Verify(l2.Path()); err != nil {
		t.Fatalf("verify after reopen: %v", err)
	}
	entries, _ := l2.Tail(1)
	if len(entries) != 1 || entries[0].Detail != "after-restart" {
		t.Fatalf("tail after restart: %+v", entries)
	}
}

// A legacy oversized file (pre-rotation, e.g. grown by an
// unauthenticated flood) is rotated on startup instead of being
// appended to forever.
func TestOversizedLegacyFileRotatesOnOpen(t *testing.T) {
	dir := t.TempDir()
	l, err := newWithLimits(dir, 1<<20, 2) // effectively no rotation
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		l.Log("tok1", OpTokenAuthFail, fmt.Sprintf("seq-%d", i), "unauthorized")
	}
	l.Close()
	l2, err := newWithLimits(dir, 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	if _, err := os.Stat(filepath.Join(dir, "audit.log.1")); err != nil {
		t.Fatalf("oversized file not rotated on open: %v", err)
	}
	l2.Log("tok1", OpReport, "fresh", "ok")
	if err := Verify(l2.Path()); err != nil {
		t.Fatalf("verify after legacy rotation: %v", err)
	}
}

// Deleting a line inside a rotated file is still detected.
func TestVerifyDetectsDeletionInRotatedFile(t *testing.T) {
	dir := t.TempDir()
	l, err := newWithLimits(dir, 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for i := 0; i < 60; i++ {
		l.Log("tok1", OpExecSubmit, fmt.Sprintf("seq-%d", i), "ok")
	}
	rotated := filepath.Join(dir, "audit.log.1")
	data, err := os.ReadFile(rotated)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("rotated file too small for test: %d lines", len(lines))
	}
	tampered := strings.Join(append(lines[:1], lines[2:]...), "\n") + "\n"
	if err := os.WriteFile(rotated, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(l.Path()); err == nil {
		t.Fatal("verify passed a rotated file with a deleted line")
	}
}

// One entry cannot be unbounded: a huge detail is capped before
// hashing, and the chain still verifies.
func TestHugeDetailCappedAndVerifies(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Log("", OpTokenAuthFail, "GET /"+strings.Repeat("a", 100000), "unauthorized")
	entries, err := l.Tail(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || len(entries[0].Detail) > maxFieldBytes+32 {
		t.Fatalf("detail not capped: %d bytes", len(entries[0].Detail))
	}
	if err := Verify(l.Path()); err != nil {
		t.Fatalf("verify capped entry: %v", err)
	}
}
