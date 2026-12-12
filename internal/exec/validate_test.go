package exec

import "testing"

func TestLauncherFailedNeedsBoth(t *testing.T) {
	// Exit 125 alone is the child exiting 125.
	if LauncherFailed(125, "fatal: not a git repository\n") {
		t.Fatal("exit 125 without the marker must not count as a launcher failure")
	}
	// The marker alone (a child printing the same words) is not
	// a launcher failure either.
	if LauncherFailed(1, "musebridge-launcher: something\n") {
		t.Fatal("marker without exit 125 must not count as a launcher failure")
	}
	// Both together are a launcher failure.
	if !LauncherFailed(125, "musebridge-launcher: CreateProcess: file not found\n") {
		t.Fatal("exit 125 plus the marker line must count as a launcher failure")
	}
	// The marker must start a line: mid-line text does not count.
	if LauncherFailed(125, "note: musebridge-launcher: not at line start\n") {
		t.Fatal("a marker that does not start a line must not count")
	}
}
