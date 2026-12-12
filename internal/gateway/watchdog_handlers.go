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
