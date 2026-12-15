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

// untracked lists untracked files. An error is returned, never
// folded into an empty list: "could not list" read as "none"
// would let undo delete files that pre-date the task.
func untracked(ctx context.Context, root, pathspec string) ([]string, error) {
	out, err := git(ctx, root, "ls-files", "--others", "--exclude-standard", "--", pathspec)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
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
			// The lock lives in the resolved repo, which may be a
			// child of dir (parent-of-repo workspace).
			if repoDir, _, _ := resolveRepoDir(ctx, dir); repoDir != "" {
				clearStaleIndexLock(ctx, repoDir)
			}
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

// resolveRepoDir finds the repo to checkpoint. The reported
// workspace is often the project folder while the repo lives one
// level down (e.g. workspace "muse-pc-bridge", repo in "v03/"):
// git only searches upward, so a parent-of-repo workspace used to
// be misreported as "not a git repo" and lose its save-point.
// Look one level down: exactly one child repo is unambiguous and
// gets checkpointed; several child repos is ambiguous and is
// reported plainly instead of guessing which one the task edits.
// displayDir names the directory that was actually searched,
// without leaking the full path: the last two segments identify it
// (e.g. "Muse/muse-pc-bridge") while the user's home path stays out
// of notes that travel into task streams and reports.
func displayDir(dir string) string {
	clean := filepath.Clean(dir)
	base := filepath.Base(clean)
	parent := filepath.Base(filepath.Dir(clean))
	if parent == "." || parent == string(filepath.Separator) || parent == base {
		return base
	}
	return parent + "/" + base
}

// nameTokens splits a folder name into lowercase word tokens on
// separators and camel-case boundaries: "MuseBridge-repo" ->
// [muse bridge repo], "muse-pc-bridge" -> [muse pc bridge].
func nameTokens(name string) []string {
	var toks []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			toks = append(toks, strings.ToLower(string(cur)))
			cur = nil
		}
	}
	prevLower := false
	for _, r := range name {
		isUpper := r >= 'A' && r <= 'Z'
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		switch {
		case isUpper && prevLower:
			flush()
			cur = append(cur, r)
		case isUpper || isLower || isDigit:
			cur = append(cur, r)
		default:
			flush()
		}
		prevLower = isLower
	}
	flush()
	return toks
}

// siblingRepo maps a nonexistent reported workspace to a sibling
// git repo with a clearly matching name, or "" when no sibling is
// an unambiguous match. Matching needs at least two distinct
// shared tokens covering a strict majority of the reported name
// (2 of 3 passes, 2 of 4 does not), so a stray "muse"
// folder never captures an unrelated task's save-point.
func siblingRepo(dir string) string {
	parent := filepath.Dir(dir)
	seen := map[string]bool{}
	var want []string
	for _, tok := range nameTokens(filepath.Base(dir)) {
		if !seen[tok] {
			seen[tok] = true
			want = append(want, tok)
		}
	}
	if len(want) == 0 {
		return ""
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return ""
	}
	bestScore := 0
	var best []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(parent, e.Name(), ".git")); err != nil {
			continue
		}
		have := map[string]bool{}
		for _, tok := range nameTokens(e.Name()) {
			have[tok] = true
		}
		score := 0
		for _, tok := range want {
			if have[tok] {
				score++
			}
		}
		if score < 2 || score*2 <= len(want) {
			continue
		}
		switch {
		case score > bestScore:
			bestScore, best = score, []string{e.Name()}
		case score == bestScore:
			best = append(best, e.Name())
		}
	}
	if len(best) == 1 {
		return filepath.Join(parent, best[0])
	}
	// Tie: a "-repo" source checkout is the truth a save-point
	// belongs on; a same-named deployment folder is not.
	var repos []string
	for _, name := range best {
		for _, tok := range nameTokens(name) {
			if tok == "repo" {
				repos = append(repos, name)
			}
		}
	}
	if len(repos) == 1 {
		return filepath.Join(parent, repos[0])
	}
	return ""
}

func resolveRepoDir(ctx context.Context, dir string) (string, string, string) {
	if _, err := git(ctx, dir, "rev-parse", "--show-toplevel"); err == nil {
		return dir, "", ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		// The reported workspace is often the cloud-side project
		// name while the PC folder carries a different name (e.g.
		// reported "muse-pc-bridge", PC has "MuseBridge-repo").
		// The child-repo search below never runs for a nonexistent
		// dir, so map sideways first: sibling repos whose name
		// shares most name tokens with the reported one. A unique
		// best match wins; a tie prefers a "-repo" source checkout
		// over a deployment folder; anything else stays unguessed.
		if sib := siblingRepo(dir); sib != "" {
			return sib, "", filepath.Base(sib)
		}
		// Nonexistent/unreadable is a different problem from
		// "not a repo", and the note must say which directory was
		// searched or the misreport cannot be located at all.
		return "", "查找的目录「" + displayDir(dir) + "」不存在或读不了，没法留存档点，改动不可撤销；报计划时确认 workspace 写的是电脑上真实存在的项目目录", ""
	}
	var repos []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), ".git")); err == nil {
			repos = append(repos, e.Name())
		}
	}
	switch len(repos) {
	case 1:
		return filepath.Join(dir, repos[0]), "", ""
	case 0:
		return "", "在「" + displayDir(dir) + "」和它的一层子目录里没找到 git 仓库，改动不可撤销；报计划时把 workspace 写到具体仓库目录", ""
	default:
		return "", "「" + displayDir(dir) + "」下有多个 git 仓库（" + strings.Join(repos, "、") + "），无法确定存档哪一个，改动不可撤销；报计划时把 workspace 写到具体仓库目录", ""
	}
}

func takeOnce(ctx context.Context, dir string) Info {
	info := takeOnceInner(ctx, dir)
	// A sideways mapping must be disclosed: the save-point landed
	// on a differently-named repo than the one reported, and a
	// silent wrong-repo checkpoint is worse than none.
	if _, _, mapped := resolveRepoDir(ctx, dir); mapped != "" && info.Note != "" {
		info.Note = "报的目录不存在，已映射到同级仓库「" + mapped + "」留存档点；" + info.Note
	}
	return info
}

func takeOnceInner(ctx context.Context, dir string) Info {
	repoDir, note, _ := resolveRepoDir(ctx, dir)
	if repoDir == "" {
		return Info{Kind: "none", Undoable: false, Note: note}
	}
	dir = repoDir
	root, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Info{Kind: "none", Undoable: false, Note: "在「" + displayDir(dir) + "」没确认到 git 仓库根目录，改动不可撤销"}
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
	untrackedBefore, err := untracked(ctx, root, pathspec)
	if err != nil {
		return Info{Kind: "none", Undoable: false, Note: "列不出任务开始前的未跟踪文件，怕撤销误删你原有的文件，没留存档点，改动不可撤销：" + err.Error(), RepoRoot: root, Pathspec: pathspec}
	}
	info := Info{RepoRoot: root, Pathspec: pathspec, Untracked: untrackedBefore}
	// Force git to re-stat tracked files before judging dirtiness:
	// a file edited in the same second the index was written can be
	// "racily clean" and status would wrongly report a clean tree,
	// checkpointing at HEAD and letting undo eat the user's edit.
	if _, err := git(ctx, root, "update-index", "-q", "--refresh"); err != nil && strings.Contains(err.Error(), "index.lock") {
		return Info{Kind: "none", Undoable: false, Note: "git 索引被占用（index.lock），存档点稍后重试", RepoRoot: root, Pathspec: pathspec}
	}
	// A failed status must never read as a clean tree: that
	// checkpoints at HEAD and undo then eats the user's
	// uncommitted edits. Fail closed (not undoable, said plainly).
	status, err := git(ctx, root, "status", "--porcelain", "--", pathspec)
	if err != nil {
		note := "git status 失败，确认不了工作区是否干净，没留存档点，改动不可撤销：" + err.Error()
		if strings.Contains(err.Error(), "index.lock") {
			note = "git 索引被占用（index.lock），存档点稍后重试"
		}
		return Info{Kind: "none", Undoable: false, Note: note, RepoRoot: root, Pathspec: pathspec}
	}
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
	untrackedNow, err := untracked(ctx, info.RepoRoot, info.Pathspec)
	if err != nil {
		return nil, fmt.Errorf("列不出未跟踪文件，改动汇总不完整：%w", err)
	}
	for _, u := range untrackedNow {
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
	untrackedNow, err := untracked(ctx, info.RepoRoot, info.Pathspec)
	if err != nil {
		return "", fmt.Errorf("列不出未跟踪文件，diff 不完整：%w", err)
	}
	for _, u := range untrackedNow {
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
// and removes files created during the task (untracked or staged).
// Files that existed before the task are preserved; a pre-existing
// untracked file staged during the task is only unstaged.
//
// Undo never destroys the pre-undo state: before touching anything
// it snapshots tracked changes with `git stash create` (objects
// only) and moves task-created files into
// .git/musebridge-undo/<time>-<checkpoint>/files/ instead of
// deleting them, so a mistaken undo (or a file another task or the
// user created in the same window) is recoverable. This also
// covers a tracked file deleted and recreated during the task:
// plain `git checkout <ref> -- .` silently overwrites the
// recreation, so it is moved to the backup first. If the backup
// cannot be made, undo refuses rather than proceeding unbacked.
// Returns the backup directory.
func Undo(ctx context.Context, info Info) (string, error) {
	if !info.Undoable {
		return "", fmt.Errorf("%s", info.Note)
	}
	backupDir, err := makeUndoBackupDir(ctx, info)
	if err != nil {
		return "", fmt.Errorf("撤销前备份失败，已取消撤销：%w", err)
	}
	// Snapshot tracked changes before checkout overwrites them.
	snapshot, err := git(ctx, info.RepoRoot, "stash", "create", "musebridge undo backup")
	if err != nil {
		return "", fmt.Errorf("撤销前备份失败，已取消撤销：%w", err)
	}
	head, _ := git(ctx, info.RepoRoot, "rev-parse", "HEAD")

	before := map[string]bool{}
	for _, u := range info.Untracked {
		before[u] = true
	}
	stagedAdded, err := stagedAddedFiles(ctx, info)
	if err != nil {
		return "", fmt.Errorf("撤销前备份失败，已取消撤销：%w", err)
	}

	var moved []string
	// rollback puts moved files back; failures are returned so
	// the caller can say exactly what is still only in the backup
	// instead of implying everything was restored.
	rollback := func() error {
		var errs []error
		for _, rel := range moved {
			dst := filepath.Join(info.RepoRoot, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", rel, err))
				continue
			}
			if err := os.Rename(filepath.Join(backupDir, "files", filepath.FromSlash(rel)), dst); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", rel, err))
			}
		}
		return errors.Join(errs...)
	}
	failWithRollback := func(cause error) (string, error) {
		if rerr := rollback(); rerr != nil {
			return "", fmt.Errorf("%w；且回滚没完全成功，这些文件还在备份 %s 里：%w", cause, backupDir, rerr)
		}
		return "", cause
	}
	moveToBackup := func(rel string) error {
		src := filepath.Join(info.RepoRoot, filepath.FromSlash(rel))
		dst := filepath.Join(backupDir, "files", filepath.FromSlash(rel))
		if err := moveFile(src, dst); err != nil {
			return err
		}
		moved = append(moved, rel)
		pruneEmptyParents(info.RepoRoot, filepath.Dir(src))
		return nil
	}

	// Staged new files survive `git checkout <ref> -- .`, so handle
	// them explicitly: pre-existing ones are only unstaged, the
	// rest move to the backup and are unstaged.
	for _, rel := range stagedAdded {
		if !before[rel] {
			if err := moveToBackup(rel); err != nil {
				return failWithRollback(fmt.Errorf("撤销前备份失败，已取消撤销：%w", err))
			}
		}
		if _, err := git(ctx, info.RepoRoot, "rm", "--cached", "-q", "--ignore-unmatch", "--", rel); err != nil {
			return failWithRollback(err)
		}
	}
	untrackedNow, err := untracked(ctx, info.RepoRoot, info.Pathspec)
	if err != nil {
		return failWithRollback(fmt.Errorf("列不出未跟踪文件，已取消撤销（怕误删任务开始前的文件）：%w", err))
	}
	for _, rel := range untrackedNow {
		if before[rel] {
			continue
		}
		if err := moveToBackup(rel); err != nil {
			return failWithRollback(fmt.Errorf("撤销前备份失败，已取消撤销：%w", err))
		}
	}
	if _, err := git(ctx, info.RepoRoot, "checkout", info.Ref, "--", info.Pathspec); err != nil {
		if rerr := rollback(); rerr != nil {
			return "", fmt.Errorf("撤销失败（备份在 %s）：%w；且回滚没完全成功，这些文件还在备份里：%w", backupDir, err, rerr)
		}
		return "", fmt.Errorf("撤销失败（备份在 %s）：%w", backupDir, err)
	}
	writeUndoBackupReadme(backupDir, info, snapshot, head, moved)
	return backupDir, nil
}

func makeUndoBackupDir(ctx context.Context, info Info) (string, error) {
	gitDir, err := git(ctx, info.RepoRoot, "rev-parse", "--git-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(info.RepoRoot, gitDir)
	}
	base := filepath.Join(gitDir, "musebridge-undo",
		time.Now().Format("20060102-150405")+"-"+short(info.Ref))
	dir := base
	for i := 2; ; i++ {
		if err := os.MkdirAll(filepath.Join(dir, "files"), 0o755); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "README.txt")); os.IsNotExist(err) {
				return dir, nil
			}
		} else {
			return "", err
		}
		dir = fmt.Sprintf("%s-%d", base, i)
	}
}

// stagedAddedFiles lists files in the index that the checkpoint
// does not have (created and staged during the task).
func stagedAddedFiles(ctx context.Context, info Info) ([]string, error) {
	out, err := git(ctx, info.RepoRoot, "diff", "--cached", "--diff-filter=A", "--name-only", info.Ref, "--", info.Pathspec)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

func moveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-device fallback: copy, then remove the original.
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
		return os.Remove(src)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, data, st.Mode().Perm()); err != nil {
		return err
	}
	return os.Remove(src)
}

func pruneEmptyParents(root, dir string) {
	for dir != root && strings.HasPrefix(dir, root) {
		if err := os.Remove(dir); err != nil {
			return // not empty: stop
		}
		dir = filepath.Dir(dir)
	}
}

func writeUndoBackupReadme(dir string, info Info, snapshot, head string, moved []string) {
	var b strings.Builder
	b.WriteString("MuseBridge 撤销备份\n")
	b.WriteString("撤销到的存档点：" + info.Ref + "\n")
	if snapshot != "" {
		b.WriteString("撤销前已跟踪文件的改动快照：" + snapshot + "\n")
		b.WriteString("找回已跟踪改动：在仓库里运行 git stash apply " + snapshot + "\n")
	} else if head != "" {
		b.WriteString("撤销前没有未提交的已跟踪改动，当时 HEAD：" + head + "\n")
	}
	if len(moved) > 0 {
		b.WriteString("撤销时移走的新文件（在 files/ 下按原路径存放）：\n")
		for _, rel := range moved {
			b.WriteString("  " + rel + "\n")
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "README.txt"), []byte(b.String()), 0o644)
}
