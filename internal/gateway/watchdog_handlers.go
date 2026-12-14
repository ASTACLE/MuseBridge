package gateway

import (
	"net/http"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// watchdog_handlers.go: stall auto-recovery API for the VM-side
// watchdog cron. GET lists this token's stalled tasks; POST claim
// leases one for recovery and returns the context pack. The claim
// itself leaves the "已自动接续" line in the stream.

func (s *Server) watchdogTasksHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tasks := s.act.StalledTasks(tok.ID, activity.StalledAfter)
	if tasks == nil {
		tasks = []activity.Task{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"stalled": tasks})
}

func (s *Server) watchdogClaimHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		TaskID      string `json:"task_id"`
		MinStallSec *int   `json:"min_stall_sec"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	minStall := activity.StalledAfter
	if req.MinStallSec != nil && *req.MinStallSec >= 0 {
		minStall = time.Duration(*req.MinStallSec) * time.Second
	}
	claim := s.act.ClaimRecovery(req.TaskID, tok.ID, minStall)
	if claim.Claimed && claim.Task != nil {
		s.act.Record(activity.Event{
			TokenID: tok.ID, TaskID: claim.Task.ID, Tool: "report",
			Target: "检测到停滞，已自动接续：恢复代理带着上下文继续这个任务，你不用提醒",
			Status: "ok", Category: "report",
		})
	}
	writeJSON(w, http.StatusOK, claim)
}

// heartbeatHandler answers POST /api/v1/heartbeat from the
// local-work sentinel: real file-change evidence that moves the
// silence clock without entering the stream or refreshing report
// gates. Ownership checked like reports.
func (s *Server) heartbeatHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		TaskID string `json:"task_id"`
		Phase  string `json:"phase"`
		Detail string `json:"detail"`
		Files  int    `json:"files_changed"`
		// Multi-source signals from the MuseMesh node sentinel
		// (item 1). All optional; old nodes send files_changed only.
		ChangedPaths   []string `json:"changed_paths"`
		DiffLines      int      `json:"diff_lines"`
		ChildCPUMs     int64    `json:"child_cpu_ms"`
		ChildIOBytes   int64    `json:"child_io_bytes"`
		NetBytes       int64    `json:"net_bytes"`
		ToolCallsDelta int      `json:"tool_calls_delta"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	t, ok := s.act.TaskByID(req.TaskID)
	if !ok || t.TokenID != tok.ID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown task_id " + req.TaskID})
		return
	}
	sg := activity.Signals{
		ChangedPaths: req.ChangedPaths, DiffLines: req.DiffLines,
		ChildCPUMs: req.ChildCPUMs, ChildIOBytes: req.ChildIOBytes,
		NetBytes: req.NetBytes, ToolCallsDelta: req.ToolCallsDelta,
	}
	if len(sg.ChangedPaths) == 0 && req.Files > 0 && sg.DiffLines == 0 {
		// Legacy node: file count only. Treat as diff evidence of
		// that many lines-minimum so old sentinels keep working,
		// but path-level churn filtering needs changed_paths.
		sg.LegacyFiles = req.Files
	}
	task, dirs, effective, _ := s.act.HeartbeatSignals(req.TaskID, req.Phase, req.Detail, sg)
	texts := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if d.Source != "stall-feedback" {
			texts = append(texts, d.Text)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "task_id": task.ID, "pending_directives": texts,
		"stall_feedback_count": task.StallFeedbackCount, "task_status": task.Status, "effective_files": effective,
	})
}

// localStallStatsHandler: false-alarm accounting for the UI /
// acceptance checks (episodes, feedback total, false alarms).
func (s *Server) localStallStatsHandler(w http.ResponseWriter, r *http.Request) {
	st := s.act.StallStats()
	rate := 0.0
	if st.Episodes > 0 {
		rate = float64(st.FalseAlarms) / float64(st.Episodes)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"episodes": st.Episodes, "feedback_total": st.FeedbackTotal,
		"false_alarms": st.FalseAlarms, "heartbeats": st.Heartbeats,
		"false_alarm_rate": rate,
	})
}
