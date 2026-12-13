package mcp

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParseFileInfo(t *testing.T) {
	text := "size: 1907\ncreated: Tue Dec 08 2026 04:58:22 GMT+0800 (中国标准时间)\nmodified: Tue Dec 08 2026 04:58:51 GMT+0800 (中国标准时间)\naccessed: Tue Dec 08 2026 05:44:22 GMT+0800 (中国标准时间)\nisDirectory: false\nisFile: true\npermissions: 666\nhardLinks: 1"
	fi := ParseFileInfo(text)
	if fi.Size != 1907 {
		t.Fatalf("size = %d", fi.Size)
	}
	if !fi.IsFile || fi.IsDir {
		t.Fatalf("isFile/isDir = %v/%v", fi.IsFile, fi.IsDir)
	}
	if !fi.HasModified || fi.Modified.Year() != 2026 || fi.Modified.Month() != 12 || fi.Modified.Day() != 8 {
		t.Fatalf("modified = %v (has=%v)", fi.Modified, fi.HasModified)
	}
}

func TestParseHumanSize(t *testing.T) {
	cases := map[string]int64{
		"279 B":    279,
		"1.05 KB":  1075,
		"13.40 MB": 14050918,
	}
	for in, want := range cases {
		got, ok := ParseHumanSize(in)
		if !ok {
			t.Fatalf("ParseHumanSize(%q) failed", in)
		}
		if got != want {
			t.Fatalf("ParseHumanSize(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestClassify(t *testing.T) {
	if err := Classify(errors.New("Access denied - path outside allowed directories: D:\\Windows not in D:\\Workspace\\Muse")); !errors.Is(err, ErrOutsideAllowed) {
		t.Fatalf("outside allowed not classified: %v", err)
	}
	if err := Classify(errors.New("ENOENT: no such file or directory, lstat 'D:\\x'")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ENOENT not classified: %v", err)
	}
	if err := Classify(errors.New("1MCP: code -32603: Error calling tool")); !errors.Is(err, ErrServiceDown) {
		t.Fatalf("-32603 not classified: %v", err)
	}
	// schema_budget_exceeded is a per-call size failure, not a dead
	// backend: the caller must keep going past that file, not abort.
	if err := Classify(errors.New("MCP error -32000: schema_budget_exceeded")); errors.Is(err, ErrServiceDown) {
		t.Fatalf("schema_budget_exceeded misclassified as dead backend: %v", err)
	}
	if err := Classify(errors.New("something else")); errors.Is(err, ErrServiceDown) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrOutsideAllowed) {
		t.Fatalf("generic error misclassified: %v", err)
	}
}

func TestLowPriorityYieldsToWaiters(t *testing.T) {
	// A search (low priority) must not take the serialized client
	// while an interactive call is waiting; it proceeds once the
	// waiter clears, and a cancelled search gives up immediately.
	c := NewClient("http://127.0.0.1:1/mcp")
	c.waiters.Store(1)
	ctx, cancel := context.WithCancel(WithLowPriority(context.Background()))
	done := make(chan error, 1)
	go func() {
		_, err := c.callToolOnce(ctx, "x", nil)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("low-priority call did not yield, err=%v", err)
	case <-time.After(120 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled low-priority call should error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled low-priority call did not return")
	}
}
