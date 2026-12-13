package checkpoint

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	// The PC's global git may have core.autocrlf=true, which would
	// rewrite restored files to CRLF and break byte comparisons.
	run("config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "init")
	return dir
}

func TestCheckpointCleanSummaryAndUndo(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	info := Take(ctx, dir)
	if !info.Undoable || info.Kind != "commit" {
		t.Fatalf("clean checkpoint wrong: %+v", info)
	}
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "new.txt"), []byte("fresh\n"), 0o644)
	changes, err := Summary(ctx, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Fatalf("want 2 changes, got %+v", changes)
	}
	if _, err := Undo(ctx, info); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "one\n" {
		t.Fatalf("undo did not restore: %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("undo should remove task-created untracked file")
	}
}

func TestCheckpointDirtyPreservesUserChanges(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	// User's pre-existing uncommitted work + untracked file.
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("user edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("mine\n"), 0o644)
	info := Take(ctx, dir)
	if !info.Undoable || info.Kind != "stash" {
		t.Fatalf("dirty checkpoint wrong: %+v", info)
	}
	// Taking the checkpoint must not move the user's files.
	data, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "user edit\n" {
		t.Fatalf("checkpoint moved user changes: %q", data)
	}
	// Task overwrites and adds files; undo returns to user state.
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("task edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "task.txt"), []byte("task\n"), 0o644)
	if _, err := Undo(ctx, info); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "user edit\n" {
		t.Fatalf("undo lost user edit: %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "mine.txt")); err != nil {
		t.Fatal("undo deleted pre-existing untracked file")
	}
	if _, err := os.Stat(filepath.Join(dir, "task.txt")); !os.IsNotExist(err) {
		t.Fatal("undo should remove task-created file")
	}
}

// Workspace reported as the parent folder, repo one level down:
// the save-point must find the child repo instead of claiming
// "not a git repo". Several child repos must not be guessed.
func TestCheckpointFindsSingleChildRepo(t *testing.T) {
	repo := initRepo(t)
	parent := t.TempDir()
	child := filepath.Join(parent, "v03")
	if err := os.Rename(repo, child); err != nil {
		t.Fatal(err)
	}
	info := Take(context.Background(), parent)
	if !info.Undoable || info.Kind != "commit" {
		t.Fatalf("parent-of-repo checkpoint wrong: %+v", info)
	}
	// Same directory, not same string: on Windows git reports
	// forward slashes and the long user name while TempDir may
	// carry backslashes and an 8.3 short name (RUNNER~1).
	gotInfo, err := os.Stat(info.RepoRoot)
	if err != nil {
		t.Fatal(err)
	}
	wantInfo, err := os.Stat(child)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("repo root = %s, want child %s", info.RepoRoot, child)
	}
	// A second child repo makes it ambiguous: plainly not undoable.
	other := initRepo(t)
	if err := os.Rename(other, filepath.Join(parent, "other")); err != nil {
		t.Fatal(err)
	}
	info = Take(context.Background(), parent)
	if info.Undoable || !strings.Contains(info.Note, "多个 git 仓库") {
		t.Fatalf("ambiguous child repos must not be guessed: %+v", info)
	}
}

func TestCheckpointNonGitNotUndoable(t *testing.T) {
	dir := t.TempDir()
	info := Take(context.Background(), dir)
	if info.Undoable || info.Kind != "none" || info.Note == "" {
		t.Fatalf("non-git must be plainly not undoable: %+v", info)
	}
	// The note must name the directory actually searched (last two
	// segments) so a misreported workspace can be located, without
	// leaking the full path.
	want := filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)
	if !strings.Contains(info.Note, want) {
		t.Fatalf("note must name searched dir %q: %q", want, info.Note)
	}
	if strings.Contains(info.Note, dir) {
		t.Fatalf("note must not leak full path %q: %q", dir, info.Note)
	}
}

// A workspace that does not exist on this PC is not the same
// diagnosis as "not a git repo": the note must say so and name the
// directory that was looked for.
func TestCheckpointMissingDirDiagnosed(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "muse-pc-bridge")
	info := Take(context.Background(), missing)
	if info.Undoable || info.Kind != "none" {
		t.Fatalf("missing dir must be not undoable: %+v", info)
	}
	if !strings.Contains(info.Note, "不存在或读不了") || !strings.Contains(info.Note, "muse-pc-bridge") {
		t.Fatalf("missing-dir note must diagnose and name the dir: %q", info.Note)
	}
	if strings.Contains(info.Note, missing) {
		t.Fatalf("note must not leak full path %q: %q", missing, info.Note)
	}
}

// Undo must back up the pre-undo state instead of destroying it:
// tracked edits land in a stash-create snapshot, task-created
// files (untracked or staged) move into the backup directory.
func TestUndoBacksUpPreUndoState(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	info := Take(ctx, dir)
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("task edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "new.txt"), []byte("fresh\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "staged.txt"), []byte("staged\n"), 0o644)
	gitAdd(t, dir, "staged.txt")

	backup, err := Undo(ctx, info)
	if err != nil {
		t.Fatal(err)
	}
	if backup == "" {
		t.Fatal("undo must return the backup directory")
	}
	for _, name := range []string{"new.txt", "staged.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("undo should remove task-created %s from the worktree", name)
		}
		if _, err := os.Stat(filepath.Join(backup, "files", name)); err != nil {
			t.Fatalf("undo should keep %s in the backup: %v", name, err)
		}
	}
	readme, err := os.ReadFile(filepath.Join(backup, "README.txt"))
	if err != nil || len(readme) == 0 {
		t.Fatalf("backup README missing: %v", err)
	}
	// The tracked edit is recoverable from the snapshot in README.
	var snapshot string
	for _, line := range strings.Split(string(readme), "\n") {
		if len(line) > 40 {
			for _, field := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' || r == '：' }) {
				if len(field) == 40 {
					snapshot = field
				}
			}
		}
	}
	if snapshot == "" {
		t.Fatalf("no snapshot ref in backup README:\n%s", readme)
	}
	out, err := exec.Command("git", "-C", dir, "show", snapshot+":a.txt").Output()
	if err != nil || string(out) != "task edit\n" {
		t.Fatalf("snapshot does not hold pre-undo edit: %q %v", out, err)
	}
	if status := gitStatus(t, dir); status != "" {
		t.Fatalf("worktree should be clean after undo, got %q", status)
	}
}

// A tracked file deleted and recreated during the task: plain
// checkout would silently overwrite the recreation. Undo must
// move the recreation to the backup first.
func TestUndoPreservesRecreatedFile(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	info := Take(ctx, dir)
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	gitAdd(t, dir, "-A")
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("recreated\n"), 0o644)

	backup, err := Undo(ctx, info)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(data) != "one\n" {
		t.Fatalf("undo did not restore original: %q", data)
	}
	data, err = os.ReadFile(filepath.Join(backup, "files", "a.txt"))
	if err != nil || string(data) != "recreated\n" {
		t.Fatalf("recreated file not preserved in backup: %q %v", data, err)
	}
}

// A pre-existing untracked file staged during the task is only
// unstaged by undo, never moved or deleted.
func TestUndoOnlyUnstagesPreexistingFile(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	_ = os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("mine\n"), 0o644)
	info := Take(ctx, dir)
	gitAdd(t, dir, "mine.txt")

	if _, err := Undo(ctx, info); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "mine.txt"))
	if err != nil || string(data) != "mine\n" {
		t.Fatalf("pre-existing file lost: %q %v", data, err)
	}
	if status := gitStatus(t, dir); status != "?? mine.txt" {
		t.Fatalf("mine.txt should be back to untracked, status %q", status)
	}
}

func gitAdd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "add"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add %v: %v %s", args, err, out)
	}
}

func gitStatus(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// Reported workspace is the cloud project name, absent on the PC,
// while a same-named source repo sits beside it: the save-point
// must map sideways instead of repeating "directory not found".
// A deployment sibling with the same tokens must not win over
// the "-repo" source checkout, and an unrelated name stays lost.
func TestCheckpointMapsMissingWorkspaceToSiblingRepo(t *testing.T) {
	parent := t.TempDir()
	repo := initRepo(t)
	if err := os.Rename(repo, filepath.Join(parent, "MuseBridge-repo")); err != nil {
		t.Fatal(err)
	}
	deploy := initRepo(t)
	if err := os.Rename(deploy, filepath.Join(parent, "MuseBridge-v03")); err != nil {
		t.Fatal(err)
	}
	info := Take(context.Background(), filepath.Join(parent, "muse-pc-bridge"))
	if !info.Undoable {
		t.Fatalf("sibling mapping failed: %+v", info)
	}
	got, err := os.Stat(info.RepoRoot)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(filepath.Join(parent, "MuseBridge-repo"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(got, want) {
		t.Fatalf("repo root = %s, want MuseBridge-repo", info.RepoRoot)
	}
	if !strings.Contains(info.Note, "已映射到同级仓库「MuseBridge-repo」") {
		t.Fatalf("mapping must be disclosed in note: %q", info.Note)
	}
	// 2 of 4 tokens is not a strict majority: an android sibling
	// task must not land on the desktop source repo.
	info = Take(context.Background(), filepath.Join(parent, "muse-pc-bridge-android"))
	if info.Undoable {
		t.Fatalf("2/4 token match must not map: %+v", info)
	}
	info = Take(context.Background(), filepath.Join(parent, "totally-unrelated-thing"))
	if info.Undoable || !strings.Contains(info.Note, "不存在或读不了") {
		t.Fatalf("unrelated missing dir must stay unguessed: %+v", info)
	}
}
