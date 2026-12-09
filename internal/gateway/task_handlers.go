package gateway

import (
	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// task_handlers.go: task lifecycle glue between the report route,
// the checkpoint layer and the local task-card routes.

// attachCheckpoint takes the git save-point for a freshly started
// task when its workspace resolves inside the token's scope. A
// workspace that does not resolve, or is not a git repo, is marked
// not-undoable with the reason — never silently assumed safe.
func (s *Server) attachCheckpoint(tok *token.Token, task *activity.Task) {
	if task.Workspace == "" {
		cp := activity.CheckpointInfo{Kind: "none", Undoable: false, Note: "未报工作目录，无法留存档点"}
		s.act.SetTaskCheckpoint(task.ID, cp)
		task.Checkpoint = &cp
		return
	}
	abs, err := s.resolveTokenPath(tok, "muse", task.Workspace)
	if err != nil {
		cp := activity.CheckpointInfo{Kind: "none", Undoable: false, Note: "工作目录不在授权范围内，未留存档点"}
		s.act.SetTaskCheckpoint(task.ID, cp)
		task.Checkpoint = &cp
		return
	}
	cp := s.takeCheckpoint(abs, task.ID)
	s.act.SetTaskCheckpoint(task.ID, cp)
	task.Checkpoint = &cp
}
