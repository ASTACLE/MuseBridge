package gateway

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
)

// exec_diff.go: commands that edit files through a shell never
// pass the write handler, so the stream missed those edits.
// Snapshot git state before/after an exec job and emit one
// "已编辑 <relative path> +a -b" line per changed file.

type gitFileStat struct{ added, removed int }

func gitSnapshot(dir string) map[string]gitFileStat {
	out := map[string]gitFileStat{}
	if dir == "" {
		return out
	}
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		procwin.Hide(cmd) // GUI parent has no console; unhidden git flashes a black window (6x per exec)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		data, err := cmd.Output()
		if err != nil {
			return ""
		}
		return string(data)
	}
	if strings.TrimSpace(run("rev-parse", "--git-dir")) == "" {
		return out
	}
	for _, line := range strings.Split(run("diff", "--numstat", "HEAD"), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		added, _ := strconv.Atoi(parts[0])
		removed, _ := strconv.Atoi(parts[1])
		out[parts[len(parts)-1]] = gitFileStat{added, removed}
	}
	for _, path := range strings.Split(run("ls-files", "--others", "--exclude-standard"), "\n") {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		lines := 0
		if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path))); err == nil && len(data) < 2<<20 {
			lines = len(splitLines(string(data)))
		}
		out[path] = gitFileStat{added: lines}
	}
	return out
}

// recordExecFileChanges diffs two snapshots and records per-file
// edit events under the task. Returns how many lines were added.
func (s *Server) recordExecFileChanges(tokenID, taskID string, before, after map[string]gitFileStat) int {
	if taskID == "" {
		return 0
	}
	paths := map[string]bool{}
	for p := range before {
		paths[p] = true
	}
	for p := range after {
		paths[p] = true
	}
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		if before[p] != after[p] {
			sorted = append(sorted, p)
		}
	}
	sort.Strings(sorted)
	for _, p := range sorted {
		b, a := before[p], after[p]
		added := a.added - b.added
		removed := a.removed - b.removed
		if added < 0 {
			added = 0
		}
		if removed < 0 {
			removed = 0
		}
		s.act.Record(activity.Event{
			TokenID: tokenID, TaskID: taskID, Tool: "write", Target: p,
			Status: "ok", Category: "write", LinesAdded: added, LinesRemoved: removed,
			Detail: "命令改动",
		})
	}
	return len(sorted)
}

// watchExecWithDiff wraps watchExecOutput with before/after git
// snapshots of the job's working directory.
func (s *Server) watchExecWithDiff(eventID int64, jobID, tokenID, taskID, cwd string, before map[string]gitFileStat) {
	go func() {
		deadline := time.Now().Add(30 * time.Minute)
		for time.Now().Before(deadline) {
			res := s.runner.Get(jobID)
			if res == nil {
				return
			}
			if res.Status != "running" {
				s.recordExecFileChanges(tokenID, taskID, before, gitSnapshot(cwd))
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
	}()
	s.watchExecOutput(eventID, jobID)
}
