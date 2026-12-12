// Package checkpoint takes a git save-point when a task starts so
// the task's changes can be summarized and undone. Safety rules:
//   - A dirty worktree is captured with `git stash create`, which
//     only writes objects; the user's files are never moved,
//     stashed away, or committed on their behalf.
//   - A clean worktree checkpoints at HEAD.
//   - Untracked files present at start are snapshotted by name so
//     undo never deletes something that pre-dates the task; only
//     untracked files created during the task are removed.
//   - A non-git directory is reported as not undoable, plainly.
package checkpoint

import (
	"context"
	"errors"
	"fmt"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"os/exec"
)

// Info mirrors activity.CheckpointInfo plus what undo needs.
type Info struct {
	Kind      string   `json:"kind"` // commit | stash | none
	Ref       string   `json:"ref,omitempty"`
	Undoable  bool     `json:"undoable"`
	Note      string   `json:"note,omitempty"`
	RepoRoot  string   `json:"repo_root,omitempty"`
	Pathspec  string   `json:"pathspec,omitempty"`
	Untracked []string `json:"untracked,omitempty"`
}

// FileChange is one row of the change summary.
type FileChange struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	New     bool   `json:"new,omitempty"`
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=false", "-C", dir}, args...)...)
	procwin.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func untracked(ctx context.Context, root, pathspec string) []string {
	out, err := git(ctx, root, "ls-files", "--others", "--exclude-standard", "--", pathspec)
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// Take captures the save-point, retrying through transient git
// index-lock contention (another git process mid-write). A lock
// file older than two minutes with no progress is treated as
// stale and removed once, then retried — the repair path instead
// of just reporting "not undoable".
func Take(ctx context.Context, dir string) Info {
	var info Info
	for attempt := 0; attempt < 4; attempt++ {
		info = takeOnce(ctx, dir)
		if info.Undoable || !strings.Contains(info.Note, "index.lock") {
			return info
		}
		if attempt == 1 {
			clearStaleIndexLock(ctx, dir)
		}
		time.Sleep(time.Duration(attempt+1) * 400 * time.Millisecond)
	}
	return info
}

func clearStaleIndexLock(ctx context.Context, dir string) {
	gitDir, err := git(ctx, dir, "rev-parse", "--git-dir")
	if err != nil {
		return
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	lock := filepath.Join(gitDir, "index.lock")
	st, err := os.Stat(lock)
	if err == nil && time.Since(st.ModTime()) > 2*time.Minute {
		_ = os.Remove(lock)
	}
}

func takeOnce(ctx context.Context, dir string) Info {
	root, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Info{Kind: "none", Undoable: false, Note: "工作目录不是 git 仓库，改动不可撤销"}
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = "."
	}
	pathspec := filepath.ToSlash(rel)
	head, err := git(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return Info{Kind: "none", Undoable: false, Note: "仓库还没有任何提交，无法留存档点", RepoRoot: root, Pathspec: pathspec}
	}
	info := Info{RepoRoot: root, Pathspec: pathspec, Untracked: untracked(ctx, root, pathspec)}
	// Force git to re-stat tracked files before judging dirtiness:
	// a file edited in the same second the index was written can be
	// "racily clean" and status would wrongly report a clean tree,
	// checkpointing at HEAD and letting undo eat the user's edit.
	if _, err := git(ctx, root, "update-index", "-q", "--refresh"); err != nil && strings.Contains(err.Error(), "index.lock") {
		return Info{Kind: "none", Undoable: false, Note: "git 索引被占用（index.lock），存档点稍后重试", RepoRoot: root, Pathspec: pathspec}
	}
	status, _ := git(ctx, root, "status", "--porcelain", "--", pathspec)
	dirtyTracked := false
	for _, line := range strings.Split(status, "\n") {
		if line != "" && !strings.HasPrefix(line, "??") {
			dirtyTracked = true
		}
	}
	if !dirtyTracked {
		info.Kind, info.Ref, info.Undoable = "commit", head, true
		info.Note = "存档点：任务开始时的提交 " + short(head)
		return info
	}
	// Dirty tracked files: capture without touching the worktree.
	ref, err := git(ctx, root, "stash", "create", "musebridge checkpoint")
	if err == nil && ref == "" {
		// Status looked dirty (racy index) but there is nothing to
		// stash: the tree is effectively clean at HEAD.
		info.Kind, info.Ref, info.Undoable = "commit", head, true
		info.Note = "存档点：任务开始时的提交 " + short(head)
		return info
	}
	if err != nil {
		note := "工作区有未提交改动且存档失败，改动不可撤销"
		if strings.Contains(err.Error(), "index.lock") {
			note = "git 索引被占用（index.lock），存档点稍后重试"
		}
		return Info{Kind: "none", Undoable: false, Note: note, RepoRoot: root, Pathspec: pathspec}
	}
	info.Kind, info.Ref, info.Undoable = "stash", ref, true
	info.Note = "存档点：含任务开始前未提交改动的快照（未动你的文件）"
	return info
}

func short(ref string) string {
	if len(ref) > 8 {
		return ref[:8]
	}
	return ref
}

// Summary lists files changed since the checkpoint.
func Summary(ctx context.Context, info Info) ([]FileChange, error) {
	if !info.Undoable {
		return nil, fmt.Errorf("%s", info.Note)
	}
	out, err := git(ctx, info.RepoRoot, "diff", "--numstat", info.Ref, "--", info.Pathspec)
	if err != nil {
		return nil, err
	}
	var changes []FileChange
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		added, _ := strconv.Atoi(parts[0])
		removed, _ := strconv.Atoi(parts[1])
		changes = append(changes, FileChange{Path: parts[2], Added: added, Removed: removed})
		seen[parts[2]] = true
	}
	before := map[string]bool{}
	for _, u := range info.Untracked {
		before[u] = true
	}
	for _, u := range untracked(ctx, info.RepoRoot, info.Pathspec) {
		if before[u] || seen[u] {
			continue
		}
		lines := 0
		if data, err := os.ReadFile(filepath.Join(info.RepoRoot, u)); err == nil && len(data) < 2<<20 {
			lines = strings.Count(string(data), "\n")
		}
		changes = append(changes, FileChange{Path: u, Added: lines, New: true})
	}
	if changes == nil {
		changes = []FileChange{}
	}
	return changes, nil
}

// Diff returns the unified diff since the checkpoint, capped.
func Diff(ctx context.Context, info Info) (string, error) {
	if !info.Undoable {
		return "", fmt.Errorf("%s", info.Note)
	}
	out, err := git(ctx, info.RepoRoot, "diff", info.Ref, "--", info.Pathspec)
	if err != nil {
		return "", err
	}
	// Untracked files created during the task have no tracked diff;
	// synthesize one so the UI can expand them like any other file.
	before := map[string]bool{}
	for _, u := range info.Untracked {
		before[u] = true
	}
	for _, u := range untracked(ctx, info.RepoRoot, info.Pathspec) {
		if before[u] {
			continue
		}
		data, err := os.ReadFile(filepath.Join(info.RepoRoot, u))
		if err != nil || len(data) > 2<<20 {
			continue
		}
		var b strings.Builder
		b.WriteString("\ndiff --git a/" + u + " b/" + u + "\n--- /dev/null\n+++ b/" + u + "\n")
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			b.WriteString("+" + line + "\n")
		}
		out += b.String()
	}
	const cap = 200 << 10
	if len(out) > cap {
		out = out[:cap] + "\n…（diff 过长，已截断）"
	}
	return out, nil
}

// Undo restores tracked files under the pathspec to the checkpoint
// and removes untracked files created during the task. Files that
// existed before the task (tracked or untracked) are preserved.
func Undo(ctx context.Context, info Info) error {
	if !info.Undoable {
		return fmt.Errorf("%s", info.Note)
	}
	if _, err := git(ctx, info.RepoRoot, "checkout", info.Ref, "--", info.Pathspec); err != nil {
		return err
	}
	before := map[string]bool{}
	for _, u := range info.Untracked {
		before[u] = true
	}
	for _, u := range untracked(ctx, info.RepoRoot, info.Pathspec) {
		if before[u] {
			continue
		}
		if err := os.Remove(filepath.Join(info.RepoRoot, u)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
