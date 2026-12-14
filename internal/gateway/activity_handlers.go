package gateway

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// activity_handlers.go: the progress-report route Muse calls, and
// the local activity/settings routes the floating window, dashboard
// and tool catalog poll. Approval belongs to the Muse app; what
// the gateway enforces is the report-or-no-call rule and tool tiers.

// auditLog is a tiny helper so handlers record the security events
// the design calls for without repeating the nil check.
func (s *Server) auditLog(tokenID, op, detail, result string) {
	if s.audit != nil {
		s.audit.Log(tokenID, op, detail, result)
	}
}

func (s *Server) recordCallTask(tok *token.Token, taskID, tool, target string, start time.Time, bytes int64, added, removed int, status, detail string) int64 {
	return s.act.Record(activity.Event{
		TokenID: tok.ID, TaskID: taskID, Tool: tool, Target: target, Bytes: bytes, Detail: detail,
		LinesAdded: added, LinesRemoved: removed,
		DurationMs: time.Since(start).Milliseconds(), Status: status,
		Highlight: s.act.Tier(tool) == activity.TierAsk,
	})
}

type reportRequest struct {
	Project     string   `json:"project"`
	Title       string   `json:"title"` // alias for project; agents naturally send title
	Progress    int      `json:"progress"`
	Doing       string   `json:"doing"`
	Purpose     string   `json:"purpose"`
	TaskID      string   `json:"task_id"`
	Workspace   string   `json:"workspace"`
	Plan        []string `json:"plan"`
	CurrentStep int      `json:"current_step"`
	DoneStep    int      `json:"done_step"`
	Finish      bool     `json:"finish"`
	// Waiting: agent is blocked waiting for user confirmation
	// (e.g. a safety check). Report it BEFORE stopping so the
	// task page shows a yellow banner instead of a fake stall.
	// waiting:false (or any ordinary report) clears it.
	Waiting       *bool  `json:"waiting"`
	WaitingReason string `json:"waiting_reason"`
	Status        string `json:"status"` // alias: "waiting" also marks the wait
	// Actions: concrete tool actions since last report; VM-local
	// work never passes the gateway, each becomes a stream line.
	// v2 objects {verb,object,result}; legacy strings still parse.
	Actions []reportAction `json:"actions"`
	// Report v2 (2026-12-13): narrative is one human sentence
	// (what + why); summary is required to finish.
	ReportVersion int                     `json:"report_version"`
	Narrative     string                  `json:"narrative"`
	Summary       *activity.FinishSummary `json:"summary"`
	// Instruction: the user's original words for this task,
	// stored at creation as the stream anchor.
	Instruction string `json:"instruction"`
	upgradeHint string
}

// reportHandler answers POST /api/v1/report. Three shapes:
//   - {project, workspace, plan, doing, purpose}: start a task,
//     returns its task_id (write/exec calls must carry it).
//   - {task_id, doing, purpose, current_step/done_step/finish}:
//     update the task (step change, checklist tick, finish).
//   - legacy {project, progress, doing, purpose}: plain report,
//     unlocks read-only calls; write/exec still need a task_id.
func (s *Server) reportHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req reportRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// Reports must be in Chinese: the user reads the task page and
	// English step titles are useless to him. Pure-English doing /
	// purpose / plan is rejected with instructions to re-report.
	for _, f := range append([]string{req.Doing, req.Purpose, req.WaitingReason}, req.Plan...) {
		if strings.TrimSpace(f) != "" && !hasCJK(f) {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "汇报必须用中文：计划、doing、purpose 都写中文（可夹英文术语），请改成中文重新汇报",
			})
			return
		}
	}
	if strings.TrimSpace(req.Doing) == "" && strings.TrimSpace(req.Narrative) == "" && !req.Finish {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "doing is required: say what you are doing right now",
		})
		return
	}
	var currentTask *activity.Task
	if req.TaskID != "" {
		// Ownership first: a report naming another token's task (or
		// an unknown id) is refused before anything mutates — no
		// task update, no waiting mark, not even SetReport (which
		// would refresh the caller's report TTL on a refused call).
		t, ok := s.act.TaskByID(req.TaskID)
		if !ok || t.TokenID != tok.ID {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "unknown task_id " + req.TaskID + ": report a plan to start a task and get a task_id",
			})
			return
		}
		currentTask = &t
	}
	if msg, hint := validateReportV2(&req, currentTask); msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg})
		return
	} else {
		req.upgradeHint = hint
	}
	if strings.TrimSpace(req.Project) == "" {
		req.Project = strings.TrimSpace(req.Title)
	}
	if strings.TrimSpace(req.Doing) == "" {
		req.Doing = req.Narrative
	}
	// A starting report without project/title (node tools report
	// doing first) must not land on the task page as 未命名: fall
	// back to 账号名：doing. Validation above already ran, so this
	// only names the task — it never relaxes the v2 gate.
	if strings.TrimSpace(req.Project) == "" && req.TaskID == "" {
		req.Project = fallbackTaskName(tok.Name, req.Doing)
	}
	rep := s.act.SetReport(activity.Report{
		TokenID: tok.ID, Project: req.Project, Progress: req.Progress,
		Doing: req.Doing, Purpose: req.Purpose,
	})
	out := map[string]any{
		"ok": true, "progress": rep.Progress,
		"report_ttl_min": int(s.act.ReportTTL().Minutes()),
	}
	switch {
	case req.TaskID != "" && ((req.Waiting != nil && *req.Waiting) || req.Status == "waiting"):
		task, ok, armed := s.act.SetTaskWaitingConfirm(req.TaskID, req.WaitingReason, s.act.AutoContinueOn())
		if !ok || task.TokenID != tok.ID {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "unknown task_id " + req.TaskID + ": report a plan to start a task and get a task_id",
			})
			return
		}
		out["task_id"] = task.ID
		out["task"] = task
		out["waiting"] = true
		if armed {
			out["auto_continue"] = true
			out["auto_continue_in_sec"] = int(activity.AutoContinueDelay.Seconds())
			out["instruction"] = "已授权项目自动继续已开启：等 5 秒倒计时结束直接继续刚才的工作，不要停下回合，不要再问用户；任务页横幅会显示倒计时并记录日志"
			s.act.Record(activity.Event{TokenID: tok.ID, TaskID: task.ID, Tool: "report", Target: "等待确认（将自动继续）：" + task.WaitingReason, Status: "ok", Category: "directive", Source: "system"})
			s.auditLog(tok.ID, audit.OpReport, "auto-continue armed "+task.ID+" "+task.WaitingReason, "ok")
		} else {
			out["auto_continue"] = false
			out["instruction"] = "已在任务页黄色横幅显式提示用户等什么。向用户说明并请用户回复「确认继续」；用户确认后带 waiting:false 汇报再继续。删除/公开/凭据类永远要人工确认"
			s.act.Record(activity.Event{TokenID: tok.ID, TaskID: task.ID, Tool: "report", Target: "等待你确认：" + task.WaitingReason, Status: "blocked", Category: "blocked"})
		}
	case req.TaskID != "":
		task, ok := s.act.UpdateTask(req.TaskID, req.Plan, req.CurrentStep, req.DoneStep, req.Doing, req.Purpose, req.Finish)
		if !ok || task.TokenID != tok.ID {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "unknown task_id " + req.TaskID + ": report a plan to start a task and get a task_id",
			})
			return
		}
		out["task_id"] = task.ID
		out["task"] = task
		if dirs := s.act.TakeDirectives(task.ID); len(dirs) > 0 {
			texts := make([]string, len(dirs))
			for i, d := range dirs {
				texts[i] = d.Text
			}
			out["user_directives"] = texts
		}
		if task.Status == activity.TaskPaused {
			out["task_paused"] = true
		}
		if task.Status == activity.TaskStopped {
			out["task_stopped"] = true
		}
		s.act.Record(activity.Event{TokenID: tok.ID, TaskID: task.ID, Tool: "report", Target: reportText(&req), Status: "ok", Detail: req.Purpose})
	case len(req.Plan) > 0 || req.Workspace != "":
		task := s.act.StartTask(tok.ID, req.Project, req.Workspace, req.Plan, req.Doing, req.Purpose)
		if req.Finish {
			if done, ok := s.act.UpdateTask(task.ID, nil, 0, 0, req.Doing, req.Purpose, true); ok {
				task = done
			}
		}
		if !task.Reused {
			s.attachCheckpoint(tok, &task)
		} else {
			out["reused_task"] = true
		}
		// A reused paused/waiting task keeps that state (StartTask
		// no longer auto-resumes it); say so explicitly so the
		// agent does not read the 200 as permission to proceed.
		if task.Status == activity.TaskPaused {
			out["task_paused"] = true
		}
		if task.Status == activity.TaskWaiting {
			out["task_waiting"] = true
		}
		out["task_id"] = task.ID
		out["task"] = task
		if task.Warning != "" {
			out["warning"] = task.Warning
		}
		s.act.Record(activity.Event{TokenID: tok.ID, TaskID: task.ID, Tool: "report", Target: reportText(&req), Status: "ok", Detail: req.Purpose})
	default:
		out["hint"] = "还没领任务：下一步 POST /api/v1/report 报计划 {\"project\":\"项目名\",\"workspace\":\"工作区目录\",\"plan\":[\"第一步\",\"第二步\"],\"doing\":\"正在做什么\",\"purpose\":\"为什么做\"} 拿到 task_id，写/执行调用带 task_id 重试"
		s.act.Record(activity.Event{TokenID: tok.ID, Tool: "report", Target: reportText(&req), Status: "ok", Detail: req.Purpose})
	}
	if strings.TrimSpace(req.Instruction) != "" {
		if tid, _ := out["task_id"].(string); tid != "" {
			inst := strings.TrimSpace(req.Instruction)
			s.act.SetTaskInstruction(tid, inst)
			// Follow-up instruction in the same task: bubble it
			// into the stream (plan revision rides req.Plan,
			// mergePlan keeps done ticks).
			if req.TaskID != "" && s.act.AppendFollowUpInstruction(tid, inst) {
				s.act.Record(activity.Event{TokenID: tok.ID, TaskID: tid, Tool: "directive", Target: inst, Status: "ok", Category: "directive", Source: "user"})
				out["follow_up_bubbled"] = true
			}
		}
	}
	if req.upgradeHint != "" {
		out["upgrade_hint"] = req.upgradeHint
	}
	for i, a := range req.Actions {
		if i >= 20 {
			break
		}
		if text := a.text(); text != "" {
			tid, _ := out["task_id"].(string)
			s.act.Record(activity.Event{TokenID: tok.ID, TaskID: tid, Tool: "action", Target: text, Status: "ok", Category: "action"})
		}
	}
	if req.Finish {
		if tid, _ := out["task_id"].(string); tid != "" {
			s.act.Record(activity.Event{TokenID: tok.ID, TaskID: tid, Tool: "finish", Target: req.Narrative, Status: "ok", Category: "finish", Summary: req.Summary})
		}
	}
	s.auditLog(tok.ID, audit.OpReport, req.Project+" "+req.Doing, "ok")
	writeJSON(w, http.StatusOK, out)
}

// fallbackTaskName names a task whose report carried no
// project/title: 账号名：doing (doing trimmed to a readable
// length), or 账号名的任务 when even doing is empty.
func fallbackTaskName(accountName, doing string) string {
	name := strings.TrimSpace(accountName)
	if name == "" {
		name = "未命名账号"
	}
	doing = strings.TrimSpace(doing)
	if doing == "" {
		return name + "的任务"
	}
	if r := []rune(doing); len(r) > 40 {
		doing = string(r[:40]) + "…"
	}
	return name + "：" + doing
}

// localActivityHandler answers GET /local/v1/activity: reports,
// recent events and the last minute's transfer volume, for the
// floating window and dashboard.
func (s *Server) localActivityHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	if taskID := q.Get("task_id"); taskID != "" {
		offset, _ := strconv.Atoi(q.Get("offset"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		events, total := s.act.EventsPage(taskID, offset, limit)
		writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "events": events, "total": total, "offset": offset})
		return
	}
	// Default snapshot carries every task's own events (per-task
	// cap 2000), not one global 300 pool.
	writeJSON(w, http.StatusOK, s.act.Snapshot(0))
}

type settingsRequest struct {
	Mode            string   `json:"mode"`
	Tool            string   `json:"tool"`
	Tier            string   `json:"tier"`
	RepoURL         *string  `json:"repo_url"`
	OsakaGatewayURL *string  `json:"osaka_gateway_url"`
	AutoContinue    *bool    `json:"auto_continue"`
	ApprovalMode    *string  `json:"approval_mode"`
	SandboxEnabled  *bool    `json:"sandbox_enabled"`
	NetAllowlist    []string `json:"net_allowlist"`
}

// settingsResponse is the activity settings plus the Link config
// state the Settings page shows. The Link secret itself is never
// included — only whether it is set (see link_secret.go).
func (s *Server) settingsResponse() map[string]any {
	out := map[string]any{}
	if b, err := json.Marshal(s.act.Settings()); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	if cfg, err := loadLinkConfig(s.cfg.DataDir); err == nil {
		out["link_secret_set"] = cfg.Secret != ""
		out["link_network_name"] = cfg.NetworkName
		out["link_peers"] = cfg.Peers
	} else {
		out["link_secret_set"] = false
	}
	return out
}

// localSettingsHandler answers GET/POST /local/v1/settings: the
// strictness mode and per-tool tiers. POST sets the mode (when
// mode is given) or one tool's tier (when tool+tier are given).
func (s *Server) localSettingsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.settingsResponse())
	case http.MethodPost:
		var req settingsRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Mode != "" && !s.act.SetMode(req.Mode) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "mode must be strict, standard or loose"})
			return
		}
		if req.RepoURL != nil {
			s.act.SetRepoURL(*req.RepoURL)
		}
		if req.OsakaGatewayURL != nil {
			v := strings.TrimSuffix(strings.TrimSpace(*req.OsakaGatewayURL), "/")
			if v != "" {
				u, err := url.Parse(v)
				if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "大阪网关入口要填 https 地址，没上线就留空"})
					return
				}
			}
			s.act.SetOsakaGatewayURL(v)
		}
		if req.AutoContinue != nil {
			s.act.SetAutoContinue(*req.AutoContinue)
		}
		if req.ApprovalMode != nil {
			if !s.act.SetApprovalMode(*req.ApprovalMode) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "approval_mode must be ask, auto or full"})
				return
			}
			if *req.ApprovalMode == activity.ApprovalFull {
				// Full access is conspicuous + audited. It releases
				// most ask-tier actions unasked, but three ask
				// classes still card (protected-read, out-of-scope,
				// cross-node), deny hard lines still refuse, and
				// the sandbox switch is untouched (separate control).
				if s.audit != nil {
					s.audit.LogEvent(audit.Event{
						Op: audit.OpApproval, Result: "full_access_enabled",
						Detail:   "完全允许已开启：多数动作不问直接放行；仍弹卡：读受保护路径、越界、跨节点；deny 硬线直接拒绝，沙箱开关独立",
						Security: true,
					})
				}
				s.act.Record(activity.Event{
					Tool: "auto-review", Category: "auto-review", Status: "blocked",
					Security: true, Highlight: true,
					Target:     "完全允许已开启：多数动作不问直接放行；读受保护路径/越界/跨节点仍弹卡，deny 硬线直接拒绝",
					Detail:     "沙箱开关独立不变；在胶囊或设置页可切回默认审批/自动审查",
					ReasonCode: "full_access_enabled",
				})
			}
		}
		if req.SandboxEnabled != nil || req.NetAllowlist != nil {
			on := s.act.SandboxOn()
			if req.SandboxEnabled != nil {
				on = *req.SandboxEnabled
			}
			s.act.SetSandbox(on, req.NetAllowlist)
		}
		if req.Tool != "" && !s.act.SetTier(req.Tool, req.Tier) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown tool or tier (allow, ask, block)"})
			return
		}
		writeJSON(w, http.StatusOK, s.settingsResponse())
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// lineDiff counts added/removed lines between two texts with an LCS
// diff, capped: very large files fall back to the line-count delta
// so a write never pays quadratic time.
func lineDiff(oldText, newText string) (added, removed int) {
	oldLines := splitLines(oldText)
	newLines := splitLines(newText)
	if len(oldLines) > 2000 || len(newLines) > 2000 {
		if d := len(newLines) - len(oldLines); d > 0 {
			return d, 0
		} else {
			return 0, -d
		}
	}
	// LCS length via rolling rows.
	prev := make([]int, len(newLines)+1)
	cur := make([]int, len(newLines)+1)
	for i := 1; i <= len(oldLines); i++ {
		for j := 1; j <= len(newLines); j++ {
			if oldLines[i-1] == newLines[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
		for j := range cur {
			cur[j] = 0
		}
	}
	common := prev[len(newLines)]
	return len(newLines) - common, len(oldLines) - common
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// localWindowMainHandler answers POST /local/v1/window/main: the
// floating window's expand button. The shell does the showing.
func (s *Server) localWindowMainHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.OpenMainWindow != nil {
		s.OpenMainWindow()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// localPortHandler saves the gateway port for the next start
// (Settings page). Takes effect on restart; startup also falls
// back to nearby ports when the chosen one is busy.
func (s *Server) localPortHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Port int `json:"port"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := config.SavePort(s.cfg.DataDir, req.Port); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "port": req.Port, "restart_required": true})
}

// hasCJK reports whether s contains a Chinese character.
func hasCJK(s string) bool {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}
