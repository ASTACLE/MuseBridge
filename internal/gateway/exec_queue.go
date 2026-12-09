package gateway

import (
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/exec"
)

// exec_queue.go: same-workspace serialization for heavy commands
// (builds, installs, restarts). Two parallel tasks compiling in
// one directory or restarting the same program corrupt each
// other's outputs; they queue instead, and the waiting task's
// card says so. Light commands never queue.

var heavyPatterns = []string{
	"go build", "npm run build", "pnpm build", "yarn build",
	"cargo build", "dotnet build", "msbuild", "cmake --build",
	"npm install", "pnpm install", "pip install", "winget install",
	"stop-process", "start-process", "taskkill", "restart-service",
	"build.ps1", "deploy",
}

func isHeavyCommand(req execRequest) bool {
	text := strings.ToLower(req.Command + " " + req.Program + " " + strings.Join(req.Args, " "))
	for _, p := range heavyPatterns {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

// acquireExecSlot blocks until this workspace's heavy-command slot
// is free. It marks the task card as waiting while queued and
// returns the release function.
func (s *Server) acquireExecSlot(workspace, taskID string) func() {
	s.cpMu.Lock()
	if s.execSlots == nil {
		s.execSlots = map[string]chan struct{}{}
	}
	slot, ok := s.execSlots[workspace]
	if !ok {
		slot = make(chan struct{}, 1)
		s.execSlots[workspace] = slot
	}
	s.cpMu.Unlock()
	select {
	case slot <- struct{}{}:
	default:
		s.act.SetTaskWaiting(taskID, "等同目录的编译/重启命令结束")
		slot <- struct{}{}
		s.act.SetTaskWaiting(taskID, "")
	}
	return func() { <-slot }
}

// releaseWhenDone frees the slot once the job reaches a terminal
// state, so a build that outlives the submit wait still holds it.
func (s *Server) releaseWhenDone(jobID string, release func()) {
	go func() {
		for {
			if res := s.runner.WaitTerminal(jobID, 30*time.Second); res != nil && exec.IsTerminal(res.Status) {
				release()
				return
			}
		}
	}()
}
