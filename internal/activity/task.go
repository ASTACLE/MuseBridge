package activity

import (
	"fmt"
	"strings"
	"time"
)

// task.go: parallel-task identity (2026-12-09 "看得见" direction).
// One Muse account may run several sessions on several projects at
// once; the connector calls carry no session id, so the gateway
// issues a task id when Muse reports its plan at the start of a
// task. Write/exec calls must carry that id or they are refused;
// read-only calls may carry it for attribution. The sidebar renders
// one card per task: plan checklist, current action, elapsed time,
// last-activity age, change summary.

const (
	TaskRunning = "running"
	TaskDone    = "done"
	TaskStalled = "stalled"
	// TaskWaiting: agent explicitly reported it is blocked waiting
	// for the user to confirm (e.g. a safety check). Distinct from
	// stalled: we know why it stopped and what unblocks it.
	TaskWaiting   = "waiting"
	TaskCloseable = "closeable"
)

const (
	StepPending    = "pending"
	StepInProgress = "in_progress"
	StepDone       = "done"
)

// PlanStep is one checklist item the agent declared.
type PlanStep struct {
	Title  string `json:"title"`
	Status string `json:"status"` // pending | in_progress | done
}

// CheckpointInfo describes the git save-point taken when the task
// started (filled by the gateway via internal/checkpoint).
type CheckpointInfo struct {
	Kind     string `json:"kind"` // commit | stash | none
	Ref      string `json:"ref,omitempty"`
	Undoable bool   `json:"undoable"`
	Note     string `json:"note,omitempty"`
	RepoRoot string `json:"repo_root,omitempty"`
	Pathspec string `json:"pathspec,omitempty"`
	// Untracked is the pre-task untracked snapshot undo needs.
	// Persisted with the task so changes/undo survive a restart.
	Untracked []string `json:"untracked,omitempty"`
}

// Task is one unit of parallel work.
type Task struct {
	ID          string     `json:"id"`
	TokenID     string     `json:"token_id"`
	Project     string     `json:"project"`
	Workspace   string     `json:"workspace"`
	Plan        []PlanStep `json:"plan"`
	CurrentStep int        `json:"current_step"` // 1-based, 0 = none
	Doing       string     `json:"doing"`
	Purpose     string     `json:"purpose"`
	Status      string     `json:"status"` // running | paused | done | stopped | stalled | waiting
	Waiting     string     `json:"waiting,omitempty"`
	// WaitingReason: why the agent is waiting for confirmation,
	// in plain Chinese, shown in the task-page banner.
	WaitingReason string `json:"waiting_reason,omitempty"`
	// WaitingSince freezes the elapsed clock while waiting.
	WaitingSince *time.Time `json:"waiting_since,omitempty"`
	// WaitingAutoAt: when auto-continue will release this wait
	// (only when the user enabled it and the wait is eligible).
	WaitingAutoAt *time.Time `json:"waiting_auto_at,omitempty"`
	// AutoNote records the last auto-continue release, for the banner/log.
	AutoNote       string          `json:"auto_note,omitempty"`
	Warning        string          `json:"warning,omitempty"`
	Checkpoint     *CheckpointInfo `json:"checkpoint,omitempty"`
	StartedAt      time.Time       `json:"started_at"`
	LastReportAt   time.Time       `json:"last_report_at"`
	LastActivityAt time.Time       `json:"last_activity_at"`
	FinishedAt     *time.Time      `json:"finished_at,omitempty"`
	PausedAt       *time.Time      `json:"paused_at,omitempty"`
	PausedTotalMs  int64           `json:"paused_total_ms,omitempty"`
	Directives     []Directive     `json:"directives,omitempty"`
	IsTest         bool            `json:"is_test,omitempty"`
	// CallsSincePlanUpdate counts attributed tool calls since the
	// plan checklist was last updated (explicit tick/advance, plan
	// replacement, or auto-tick). Community pattern (Claude
	// TodoWrite / Codex update_plan): explicit checklist, exactly
	// one in-progress step, remind when it goes stale. After
	// PlanStaleAfterCalls calls the next write/exec is refused
	// until the agent updates the plan (2026-12-10).
	CallsSincePlanUpdate int  `json:"calls_since_plan_update,omitempty"`
	Reused               bool `json:"-"`
}

// CategoryOf classifies a tool call for the grouped activity feed.
func CategoryOf(tool, status string) string {
	if status == "blocked" {
		return "blocked"
	}
	switch tool {
	case "list", "read":
		return "read"
	case "search":
		return "search"
	case "write", "mkdir":
		return "write"
	case "exec":
		return "command"
	case "report":
		return "report"
	}
	return "other"
}

// NeedsTask reports whether a tool must carry a task id: anything
// that changes the machine. Read-only tools stay free so exploring
// is never gated on paperwork.
func NeedsTask(tool string) bool {
	switch tool {
	case "write", "mkdir", "exec":
		return true
	}
	return false
}

func normalizePlan(titles []string) []PlanStep {
	plan := make([]PlanStep, 0, len(titles))
	for _, t := range titles {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		plan = append(plan, PlanStep{Title: t, Status: StepPending})
	}
	return plan
}

// mergePlan replaces plan titles while preserving done status by title.
func mergePlan(old []PlanStep, titles []string) []PlanStep {
	done := map[string]bool{}
	for _, st := range old {
		if st.Status == StepDone {
			done[st.Title] = true
		}
	}
	plan := normalizePlan(titles)
	for i := range plan {
		if done[plan[i].Title] {
			plan[i].Status = StepDone
		}
	}
	return plan
}

// normalizeCurrentStep points CurrentStep at the first not-done step.
func normalizeCurrentStep(t *Task) {
	t.CurrentStep = 0
	for i := range t.Plan {
		if t.Plan[i].Status != StepDone {
			t.CurrentStep = i + 1
			t.Plan[i].Status = StepInProgress
			break
		}
	}
	if len(t.Plan) > 0 && t.CurrentStep == 0 {
		t.CurrentStep = len(t.Plan)
	}
}

// PlanStaleAfterCalls: tool calls allowed without a plan update
// before the next write/exec is refused with a reminder.
const PlanStaleAfterCalls = 3

// enforceOneInProgress repairs the checklist invariant: a running
// task with unfinished steps has exactly one in_progress step (the
// current one); an all-done plan has none (completion gate).
func enforceOneInProgress(t *Task) {
	if len(t.Plan) == 0 {
		return
	}
	allDone := true
	for _, st := range t.Plan {
		if st.Status != StepDone {
			allDone = false
		}
	}
	if allDone || t.Status == TaskDone {
		for i := range t.Plan {
			if t.Plan[i].Status == StepInProgress {
				t.Plan[i].Status = StepDone
			}
		}
		return
	}
	cur := t.CurrentStep
	if cur < 1 || cur > len(t.Plan) || t.Plan[cur-1].Status == StepDone {
		cur = 0
		for i := range t.Plan {
			if t.Plan[i].Status != StepDone {
				cur = i + 1
				break
			}
		}
	}
	t.CurrentStep = cur
	for i := range t.Plan {
		if t.Plan[i].Status == StepDone {
			continue
		}
		if i == cur-1 {
			t.Plan[i].Status = StepInProgress
		} else {
			t.Plan[i].Status = StepPending
		}
	}
}

// matchLaterStep finds a later plan step named in the report text.
func matchLaterStep(t *Task, text string) int {
	for i := t.CurrentStep; i < len(t.Plan); i++ {
		title := t.Plan[i].Title
		if title != "" && strings.Contains(text, title) {
			return i + 1
		}
		// Shared CJK bigram overlap: step titles are short Chinese
		// phrases; doing text usually reuses their keywords.
		shared := 0
		runes := []rune(title)
		for j := 0; j+1 < len(runes); j++ {
			if strings.Contains(text, string(runes[j:j+2])) {
				shared++
			}
		}
		if len(runes) >= 4 && shared >= 2 {
			return i + 1
		}
	}
	return 0
}

func samePlanTitles(plan []PlanStep, titles []string) bool {
	if len(plan) != len(titles) || len(titles) == 0 {
		return false
	}
	for i := range plan {
		if plan[i].Title != titles[i] {
			return false
		}
	}
	return true
}

func isTestTask(project, doing string, planTitles []string) bool {
	hay := project + " " + doing + " " + strings.Join(planTitles, " ")
	return strings.Contains(hay, "测试") || strings.Contains(hay, "验收") ||
		strings.Contains(strings.ToLower(hay), "test")
}

// StartTask issues a task id. When another running task already
// occupies the same workspace, the new task still starts but
// carries a warning telling the agent to use its own branch or
// directory (same-project parallelism rule, 2026-12-09).
func (s *Store) StartTask(tokenID, project, workspace string, planTitles []string, doing, purpose string) Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tasks == nil {
		s.tasks = map[string]*Task{}
	}
	// Same account + same project name = same task. Agents often
	// re-report the plan after a stall/restart; reuse instead of
	// spawning a duplicate card (one stalled, one running).
	{
		var dup *Task
		for _, other := range s.tasks {
			sameName := strings.TrimSpace(project) != "" && other.Project == project
			sameUnnamed := strings.TrimSpace(project) == "" && strings.TrimSpace(other.Project) == "" &&
				workspace != "" && other.Workspace == workspace && samePlanTitles(other.Plan, planTitles)
			if other.TokenID == tokenID && (sameName || sameUnnamed) &&
				other.Status != TaskDone && other.Status != TaskStopped {
				if dup == nil || other.LastActivityAt.After(dup.LastActivityAt) {
					dup = other
				}
			}
		}
		if dup != nil {
			for id, other := range s.tasks {
				sameName := strings.TrimSpace(project) != "" && other.Project == project
				sameUnnamed := strings.TrimSpace(project) == "" && strings.TrimSpace(other.Project) == "" &&
					workspace != "" && other.Workspace == workspace && samePlanTitles(other.Plan, planTitles)
				if id != dup.ID && other.TokenID == tokenID && (sameName || sameUnnamed) &&
					other.Status != TaskDone && other.Status != TaskStopped {
					delete(s.tasks, id)
				}
			}
			now := time.Now().UTC()
			if workspace != "" {
				dup.Workspace = workspace
			}
			if len(planTitles) > 0 {
				dup.Plan = mergePlan(dup.Plan, planTitles)
			}
			if doing != "" {
				dup.Doing = doing
			}
			if purpose != "" {
				dup.Purpose = purpose
			}
			dup.Status = TaskRunning
			dup.FinishedAt = nil
			dup.Waiting = ""
			dup.WaitingReason = ""
			dup.WaitingSince = nil
			dup.WaitingAutoAt = nil
			dup.LastReportAt = now
			dup.LastActivityAt = now
			normalizeCurrentStep(dup)
			enforceOneInProgress(dup)
			dup.CallsSincePlanUpdate = 0
			s.version++
			s.persistLocked()
			out := *dup
			out.Reused = true
			return out
		}
	}
	s.taskSeq++
	now := time.Now().UTC()
	t := &Task{
		ID: fmt.Sprintf("t-%d", s.taskSeq), TokenID: tokenID,
		Project: project, Workspace: workspace,
		Plan: normalizePlan(planTitles), Doing: doing, Purpose: purpose,
		Status: TaskRunning, StartedAt: now, LastReportAt: now, LastActivityAt: now,
		IsTest: isTestTask(project, doing, planTitles),
	}
	if len(t.Plan) > 0 {
		t.CurrentStep = 1
		t.Plan[0].Status = StepInProgress
	}
	enforceOneInProgress(t)
	if workspace != "" {
		for _, other := range s.tasks {
			if isActive(other.Status) && other.Workspace == workspace {
				t.Warning = "注意：另一个任务也在同一个工作目录里干活。写同一个文件会被拦下，建议让它换个分支或目录。"
				break
			}
		}
	}
	s.tasks[t.ID] = t
	s.version++
	s.persistLocked()
	return *t
}

// TaskByID returns a copy of one task.
func (s *Store) TaskByID(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

// ValidateTask checks a task id for a write/exec call: it must
// exist, belong to the calling token, still be running, and its
// purpose report must be fresh under the current mode. The error
// text teaches the agent how to recover.
func (s *Store) ValidateTask(id, tokenID string) (Task, string) {
	if strings.TrimSpace(id) == "" {
		return Task{}, "还没领任务，写/执行被拦。下一步：先 POST /api/v1/report，body 示例 {\"project\":\"项目名\",\"workspace\":\"工作区目录\",\"plan\":[\"第一步\",\"第二步\"],\"doing\":\"正在做什么\",\"purpose\":\"为什么做\"}，拿到返回的 task_id 后，把 task_id 加到刚才这次写/执行调用里重试；之后每次写/执行都带同一个 task_id"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, "task_id " + id + " 不存在。下一步：POST /api/v1/report 重新报计划 {\"project\":\"项目名\",\"workspace\":\"工作区目录\",\"plan\":[\"第一步\",\"第二步\"],\"doing\":\"正在做什么\",\"purpose\":\"为什么做\"} 领新 task_id，再带新 task_id 重试刚才这次调用"
	}
	if t.TokenID != tokenID {
		return Task{}, "task_id " + id + " belongs to a different token"
	}
	if t.Status == TaskStopped {
		return Task{}, "task " + id + " was stopped by the user in MuseBridge; do not continue it. Report back to the user and wait for instructions"
	}
	if t.Status == TaskWaiting {
		if t.WaitingAutoAt != nil {
			return Task{}, "任务在等自动放行（已授权项目自动继续已开启），倒计时结束后再重试；不要停下回合，等几秒重试刚才这次调用"
		}
		return Task{}, "任务在等用户确认：" + t.WaitingReason + "。先向用户说明等什么、请用户回复「确认继续」，用户确认后 POST /api/v1/report 带 {task_id:\"" + id + "\", waiting:false} 再重试"
	}
	if t.Status == TaskPaused {
		return Task{}, "task " + id + " is paused by the user in MuseBridge; wait until the user resumes it before write/exec calls"
	}
	if t.Status != TaskRunning {
		return Task{}, "任务 " + id + " 已结束。下一步：POST /api/v1/report 报新计划领新 task_id，再带新 task_id 重试刚才这次调用"
	}
	if len(t.Plan) > 0 {
		allDone := true
		for _, st := range t.Plan {
			if st.Status != StepDone {
				allDone = false
			}
		}
		if allDone {
			return Task{}, "plan all done but task not finished: POST /api/v1/report with {task_id:\"" + id + "\", finish:true} to close it, or report a new plan step first"
		}
	}
	if len(t.Plan) > 0 && t.CallsSincePlanUpdate >= PlanStaleAfterCalls {
		cur := t.CurrentStep
		title := ""
		if cur >= 1 && cur <= len(t.Plan) {
			title = t.Plan[cur-1].Title
		}
		return Task{}, fmt.Sprintf("计划太久没更新：已连续 %d 次工具调用没更新计划清单，写/执行先拦下。下一步：POST /api/v1/report 更新计划，例如 {\"task_id\":\"%s\",\"doing\":\"正在做什么\",\"purpose\":\"为什么做\",\"done_step\":%d,\"current_step\":%d}（当前步是第 %d 步「%s」；这步做完了就把 done_step/current_step 往后推，还在做这步就原样报 current_step 确认），更新完再重试刚才这次调用", t.CallsSincePlanUpdate, id, cur, cur, cur, title)
	}
	ttl := 10 * time.Minute
	switch s.settings.Mode {
	case ModeStrict:
		ttl = 5 * time.Minute
	case ModeLoose:
		ttl = 30 * time.Minute
	}
	if time.Since(t.LastReportAt) > ttl {
		return Task{}, "task purpose report expired: POST /api/v1/report with {task_id:\"" + id + "\", doing, purpose} before write/exec calls"
	}
	return *t, ""
}

// UpdateTask applies a progress report to an existing task: current
// step/purpose, plan replacement, step completion, or finish.
// doneStep is 1-based (0 = none); finishing releases file claims.
func (s *Store) UpdateTask(id string, planTitles []string, currentStep, doneStep int, doing, purpose string, finish bool) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	now := time.Now().UTC()
	if (t.Status == TaskStalled || t.Status == TaskCloseable) && !finish {
		t.Status = TaskRunning
		t.FinishedAt = nil
	}
	if t.Status == TaskWaiting && !finish {
		// Any ordinary progress report means the agent is moving
		// again (user confirmed in chat, or auto-continue fired).
		clearWaitingLocked(t, now)
		t.Status = TaskRunning
	}
	oldDoing, oldPurpose, oldStep := t.Doing, t.Purpose, t.CurrentStep
	if len(planTitles) > 0 {
		t.Plan = mergePlan(t.Plan, planTitles)
		normalizeCurrentStep(t)
	}
	if doneStep >= 1 && doneStep <= len(t.Plan) {
		for i := 0; i < doneStep; i++ {
			t.Plan[i].Status = StepDone
		}
	}
	// Auto-tick: moving to a later step ticks every step before it.
	// Agents reliably report a new doing/purpose but often forget
	// done_step/current_step, which left finished work at 0/N.
	if currentStep == 0 && doneStep == 0 && !finish && len(t.Plan) > 0 {
		if m := matchLaterStep(t, doing+" "+purpose); m > t.CurrentStep {
			currentStep = m
		} else if purpose != "" && purpose != oldPurpose && doing != "" && doing != oldDoing &&
			t.CurrentStep >= 1 && t.CurrentStep < len(t.Plan) {
			// Step purpose changed: previous step is done.
			currentStep = t.CurrentStep + 1
		}
	}
	if currentStep >= 1 && currentStep <= len(t.Plan) {
		if currentStep > oldStep {
			for i := 0; i < currentStep-1; i++ {
				t.Plan[i].Status = StepDone
			}
		}
		t.CurrentStep = currentStep
		for i := range t.Plan {
			if t.Plan[i].Status == StepInProgress && i != currentStep-1 {
				t.Plan[i].Status = StepPending
			}
		}
		if t.Plan[currentStep-1].Status != StepDone {
			t.Plan[currentStep-1].Status = StepInProgress
		}
	} else if doneStep >= 1 {
		normalizeCurrentStep(t)
	}
	if doing != "" {
		t.Doing = doing
	}
	if purpose != "" {
		t.Purpose = purpose
	}
	t.LastReportAt = now
	t.LastActivityAt = now
	// Completion gate: last step ticked must come with finish.
	// All steps done but no finish report = system催收尾.
	if !finish && len(t.Plan) > 0 {
		allDone := true
		for _, st := range t.Plan {
			if st.Status != StepDone {
				allDone = false
			}
		}
		if allDone {
			t.Waiting = "计划已全部打钩，等报完成收尾"
		}
	}
	// A plan update = explicit plan/current/done/finish report, or
	// an auto-tick advancement. Plain doing/purpose refreshes do
	// not reset the stale counter.
	if len(planTitles) > 0 || currentStep >= 1 || doneStep >= 1 || finish || t.CurrentStep != oldStep {
		t.CallsSincePlanUpdate = 0
	}
	if finish {
		for i := range t.Plan {
			t.Plan[i].Status = StepDone
		}
		if len(t.Plan) > 0 {
			t.CurrentStep = len(t.Plan)
		}
		t.Status = TaskDone
		t.FinishedAt = &now
		t.Waiting = ""
		t.WaitingReason = ""
		t.WaitingSince = nil
		t.WaitingAutoAt = nil
		for path, owner := range s.fileClaims {
			if owner == id {
				delete(s.fileClaims, path)
			}
		}
	}
	enforceOneInProgress(t)
	s.version++
	s.persistLocked()
	return *t, true
}

// TouchTask stamps activity on a task (any attributed tool call).
func (s *Store) TouchTask(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok {
		t.LastActivityAt = time.Now().UTC()
		s.version++
	}
}

// SetTaskCheckpoint attaches checkpoint info after task start.
func (s *Store) SetTaskCheckpoint(id string, cp CheckpointInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok {
		c := cp
		t.Checkpoint = &c
		s.version++
		s.persistLocked()
	}
}

// SetTaskWaiting marks/clears the queue-waiting note on a task card.
func (s *Store) SetTaskWaiting(id, waiting string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok && t.Waiting != waiting {
		t.Waiting = waiting
		s.version++
	}
}

// ClaimFile gives a task exclusive write claim on one path until
// the task finishes. A second task writing the same file is
// refused (returns the owning task id) instead of silently
// overwriting the first task's work.
func (s *Store) ClaimFile(taskID, path string) (owner string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fileClaims == nil {
		s.fileClaims = map[string]string{}
	}
	if cur, exists := s.fileClaims[path]; exists && cur != taskID {
		// A claim by a finished task is stale; take it over.
		if t, alive := s.tasks[cur]; alive && isActive(t.Status) {
			return cur, false
		}
	}
	s.fileClaims[path] = taskID
	return taskID, true
}

// StalledAfter: a running task with no activity this long is not
// running anymore (agent finished without reporting, or died).
// It is marked stalled and its clock freezes at last activity,
// instead of showing fake "进行中" forever (2026-12-09).
const StalledAfter = 5 * time.Minute

// CloseableAfter: idle this long, a stalled task is closeable
// (history, clearable, never shown as running).
const CloseableAfter = time.Hour

func (s *Store) sweepStalledLocked(now time.Time) {
	changed := false
	for id, t := range s.tasks {
		if t.Status == TaskWaiting {
			// Explicit wait: never reclassified as stalled. Only
			// the auto-continue countdown can release it here;
			// otherwise it stays visibly waiting for the user.
			if t.WaitingAutoAt != nil && !now.Before(*t.WaitingAutoAt) {
				reason := t.WaitingReason
				clearWaitingLocked(t, now)
				t.Status = TaskRunning
				t.LastReportAt = now
				t.LastActivityAt = now
				t.AutoNote = "已自动继续（已授权项目自动继续）：" + reason
				changed = true
			}
			continue
		}
		if t.Status == TaskStalled && now.Sub(t.LastActivityAt) > CloseableAfter {
			t.Status = TaskCloseable
			changed = true
			continue
		}
		if t.Status == TaskRunning && now.Sub(t.LastActivityAt) > StalledAfter {
			if t.IsTest {
				delete(s.tasks, id)
				kept := s.events[:0]
				for _, e := range s.events {
					if e.TaskID != id {
						kept = append(kept, e)
					}
				}
				s.events = kept
				for path, owner := range s.fileClaims {
					if owner == id {
						delete(s.fileClaims, path)
					}
				}
				changed = true
				continue
			}
			t.Status = TaskStalled
			if now.Sub(t.LastActivityAt) > CloseableAfter {
				t.Status = TaskCloseable
			}
			fin := t.LastActivityAt
			t.FinishedAt = &fin
			t.Waiting = ""
			for path, owner := range s.fileClaims {
				if owner == t.ID {
					delete(s.fileClaims, path)
				}
			}
			changed = true
		}
	}
	if changed {
		s.version++
		s.persistLocked()
	}
}

// tasksSnapshotLocked returns tasks newest-first (running first).
func (s *Store) tasksSnapshotLocked() []Task {
	s.sweepStalledLocked(time.Now().UTC())
	out := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		enforceOneInProgress(t)
		out = append(out, *t)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			a, b := out[i], out[j]
			if (!isActive(a.Status) && isActive(b.Status)) ||
				(a.Status == b.Status && b.StartedAt.After(a.StartedAt)) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func isActive(status string) bool {
	return status == TaskRunning || status == TaskPaused || status == TaskWaiting
}

// clearWaitingLocked ends a wait and folds the waited time into
// PausedTotalMs so the elapsed clock stays frozen for the wait.
func clearWaitingLocked(t *Task, now time.Time) {
	if t.WaitingSince != nil {
		if d := now.Sub(*t.WaitingSince).Milliseconds(); d > 0 {
			t.PausedTotalMs += d
		}
	}
	t.WaitingReason = ""
	t.WaitingSince = nil
	t.WaitingAutoAt = nil
}

// SensitiveWaitingReason reports whether a wait touches things
// auto-continue must never release: deletion, publishing,
// credentials, payment, account resets.
func SensitiveWaitingReason(reason string) bool {
	for _, kw := range []string{"删除", "删掉", "清空", "公开", "发布", "推送到公开", "凭据", "密钥", "密码", "令牌", "token", "付款", "购买", "支付", "重置账号", "注销", "转账"} {
		if strings.Contains(strings.ToLower(reason), kw) {
			return true
		}
	}
	return false
}

// AutoContinueDelay is the visible countdown before an eligible
// wait is auto-released.
const AutoContinueDelay = 5 * time.Second

// SetTaskWaitingConfirm marks a task as waiting for user
// confirmation. When auto is true (user enabled auto-continue,
// task has an authorized workspace, reason is not sensitive) the
// wait carries a release time; the report response tells the
// agent to wait out the countdown and continue. Returns the task
// and whether auto-release was armed.
func (s *Store) SetTaskWaitingConfirm(id, reason string, auto bool) (Task, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false, false
	}
	now := time.Now().UTC()
	if strings.TrimSpace(reason) == "" {
		reason = "被安全检查拦住，等你确认继续处理这个仓库"
	}
	t.Status = TaskWaiting
	t.WaitingReason = reason
	t.WaitingSince = &now
	t.WaitingAutoAt = nil
	armed := false
	if auto && strings.TrimSpace(t.Workspace) != "" && !SensitiveWaitingReason(reason) {
		at := now.Add(AutoContinueDelay)
		t.WaitingAutoAt = &at
		armed = true
	}
	t.LastReportAt = now
	t.LastActivityAt = now
	s.version++
	s.persistLocked()
	return *t, true, armed
}

// ApproveWaiting releases a manual wait (user clicked confirm in
// MuseBridge) and queues a directive so the agent sees it.
func (s *Store) ApproveWaiting(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok || t.Status != TaskWaiting {
		return Task{}, false
	}
	now := time.Now().UTC()
	clearWaitingLocked(t, now)
	t.Status = TaskRunning
	t.LastReportAt = now
	t.LastActivityAt = now
	t.Directives = append(t.Directives, Directive{Text: "用户已在 MuseBridge 确认继续，继续处理刚才被拦住的工作", At: now})
	s.version++
	s.persistLocked()
	return *t, true
}
