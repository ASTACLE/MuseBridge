package gateway

import (
	"context"
	"net/http"
	"path/filepath"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/checkpoint"
)

// takeCheckpoint captures the save-point and returns the full info
// including the pre-task untracked snapshot. It is stored on the
// task itself (persisted in tasks.json) so changes/undo keep
// working after a MuseBridge restart; the in-memory map is only
// a cache.
func (s *Server) takeCheckpoint(abs, taskID string) activity.CheckpointInfo {
	info := checkpoint.Take(context.Background(), abs)
	s.cpMu.Lock()
	s.cps[taskID] = info
	s.cpMu.Unlock()
	return activity.CheckpointInfo{
		Kind: info.Kind, Ref: info.Ref, Undoable: info.Undoable,
		Note: info.Note, RepoRoot: info.RepoRoot, Pathspec: info.Pathspec,
		Untracked: info.Untracked,
	}
}

func (s *Server) checkpointFor(taskID string) (checkpoint.Info, bool) {
	s.cpMu.Lock()
	info, ok := s.cps[taskID]
	s.cpMu.Unlock()
	if ok {
		return info, true
	}
	// After a restart the cache is empty; rebuild from the
	// persisted checkpoint on the task.
	task, found := s.act.TaskByID(taskID)
	if !found || task.Checkpoint == nil {
		return checkpoint.Info{}, false
	}
	cp := task.Checkpoint
	info = checkpoint.Info{
		Kind: cp.Kind, Ref: cp.Ref, Undoable: cp.Undoable,
		Note: cp.Note, RepoRoot: cp.RepoRoot, Pathspec: cp.Pathspec,
		Untracked: cp.Untracked,
	}
	s.cpMu.Lock()
	s.cps[taskID] = info
	s.cpMu.Unlock()
	return info, true
}

// localTaskChangesHandler: GET /local/v1/tasks/{id}/changes —
// files changed since the task checkpoint, with +/- counts and
// the (capped) diff. Local UI only. No checkpoint is a normal
// 200 with undoable=false and a Chinese note, not an error.
func (s *Server) localTaskChangesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	info, ok := s.checkpointFor(id)
	if !ok || !info.Undoable {
		note := "没有存档点，改动不可撤销。"
		if ok && info.Note != "" {
			note = info.Note
		}
		writeJSON(w, http.StatusOK, map[string]any{"undoable": false, "note": note, "changes": []any{}, "diff": ""})
		return
	}
	changes, err := checkpoint.Summary(r.Context(), info)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"undoable": false, "note": "读取改动失败，可以重试留存档点。", "changes": []any{}, "diff": ""})
		return
	}
	diff, _ := checkpoint.Diff(r.Context(), info)
	writeJSON(w, http.StatusOK, map[string]any{
		"undoable": info.Undoable, "note": info.Note,
		"changes": changes, "diff": diff,
	})
}

// localTaskCheckpointHandler: POST /local/v1/tasks/{id}/checkpoint
// — retry taking the save-point (repair path when the first
// attempt failed, e.g. git index lock contention).
func (s *Server) localTaskCheckpointHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	task, found := s.act.TaskByID(id)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	abs := ""
	if task.Checkpoint != nil && task.Checkpoint.RepoRoot != "" {
		abs = task.Checkpoint.RepoRoot
		if task.Checkpoint.Pathspec != "" && task.Checkpoint.Pathspec != "." {
			abs = filepath.Join(abs, filepath.FromSlash(task.Checkpoint.Pathspec))
		}
	}
	if abs == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "note": "不知道工作目录在哪，无法补留存档点。"})
		return
	}
	cp := s.takeCheckpoint(abs, id)
	s.act.SetTaskCheckpoint(id, cp)
	writeJSON(w, http.StatusOK, map[string]any{"ok": cp.Undoable, "note": cp.Note, "checkpoint": cp})
}

// localTaskUndoHandler: POST /local/v1/tasks/{id}/undo — restore
// the workspace to the task checkpoint. Refused while the task
// is still running/paused; the frontend stops it first after a
// warning. Local UI only.
func (s *Server) localTaskUndoHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	if task, found := s.act.TaskByID(id); found &&
		(task.Status == activity.TaskRunning || task.Status == activity.TaskPaused) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "任务还在运行，先停止它再撤销。"})
		return
	}
	info, ok := s.checkpointFor(id)
	if !ok || !info.Undoable {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "没有存档点，无法撤销。"})
		return
	}
	backup, err := checkpoint.Undo(r.Context(), info)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "撤销失败：" + err.Error()})
		return
	}
	s.act.Record(activity.Event{Tool: "report", TaskID: id, Target: "已撤销到任务开始前", Status: "ok", Category: "report"})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"backup": backup,
		"note":   "已退回任务开始前。撤销前的状态备份在 " + backup + "，退错了能从那里找回。",
	})
}
