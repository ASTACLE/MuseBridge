package gateway

import (
	"net/http"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
)

// task_control.go: local steering endpoint + incremental exec
// output watcher for the feedback stream.

// localTaskControlHandler answers POST /local/v1/tasks/{id}/control
// with {action: directive|pause|resume|stop, text}. Local UI only.
func (s *Server) localTaskControlHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	var req struct {
		Action string `json:"action"`
		Text   string `json:"text"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var task activity.Task
	var ok bool
	switch req.Action {
	case "directive", "directive-immediate":
		task, ok = s.act.AddDirective(id, req.Text)
		if ok {
			s.act.Record(activity.Event{TokenID: task.TokenID, TaskID: id, Tool: "directive", Target: strings.TrimSpace(req.Text), Status: "ok", Category: "directive", Source: "user"})
			if req.Action == "directive-immediate" {
				// Long-press send: interrupt now instead of queueing
				// for the next report/tool call.
				if n := s.cancelTaskJobs(id); n > 0 {
					s.act.Record(activity.Event{TokenID: task.TokenID, TaskID: id, Tool: "directive", Target: "立即纠偏：正在跑的命令已取消", Status: "ok", Category: "directive", Source: "system"})
				}
			}
		}
	case "approve-waiting":
		task, ok = s.act.ApproveWaiting(id)
		if ok {
			s.act.Record(activity.Event{TokenID: task.TokenID, TaskID: id, Tool: "directive", Target: "你在 MuseBridge 点了确认继续", Status: "ok", Category: "directive", Source: "system"})
		}
	case "pause", "resume", "stop":
		task, ok = s.act.SetTaskControl(id, req.Action)
		if ok {
			label := map[string]string{"pause": "你暂停了这个任务", "resume": "你恢复了这个任务", "stop": "你停止了这个任务"}[req.Action]
			if req.Action == "stop" {
				if n := s.cancelTaskJobs(id); n > 0 {
					label += "，正在跑的命令已取消"
				}
			}
			s.act.Record(activity.Event{TokenID: task.TokenID, TaskID: id, Tool: "directive", Target: label, Status: "ok", Category: "directive", Source: "system"})
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不支持的操作"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在，或指令是空的"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": task})
}

// watchExecOutput polls a running job and mirrors its output tail
// into the activity event, so the feedback stream shows command
// output incrementally instead of only after completion.
func (s *Server) watchExecOutput(eventID int64, jobID string) {
	go func() {
		deadline := time.Now().Add(30 * time.Minute)
		for time.Now().Before(deadline) {
			res := s.runner.Get(jobID)
			if res == nil {
				return
			}
			status := ""
			if res.Status != "running" {
				if res.Status == "done" {
					status = "ok"
				} else {
					status = "error"
				}
			}
			s.act.UpdateEventOutput(eventID, res.Output, status)
			if status != "" {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
	}()
}

// cancelTaskJobs cancels every still-running exec job belonging
// to a task (stop must actually stop the work, not just refuse
// future calls). Returns how many were cancelled.
func (s *Server) cancelTaskJobs(taskID string) int {
	n := 0
	for _, job := range s.jobs.Recent(200) {
		if job.TaskID != taskID {
			continue
		}
		if res := s.runner.Get(job.ID); res != nil && res.Status == "running" {
			if s.runner.Cancel(job.ID) {
				n++
			}
		}
	}
	return n
}

// localTaskDeleteHandler: DELETE /local/v1/tasks/{id} — remove
// one history task (running tasks must be stopped first).
func (s *Server) localTaskDeleteHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.act.DeleteTask(r.PathValue("id")) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "任务不存在，或还在运行（先停止再删除）"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// localTasksClearFinishedHandler: POST
// /local/v1/tasks-clear-finished — drop all done/stopped tasks.
func (s *Server) localTasksClearFinishedHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": s.act.ClearFinishedTasks()})
}
