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
	ID             string          `json:"id"`
	TokenID        string          `json:"token_id"`
	Project        string          `json:"project"`
	Workspace      string          `json:"workspace"`
	Plan           []PlanStep      `json:"plan"`
	CurrentStep    int             `json:"current_step"` // 1-based, 0 = none
	Doing          string          `json:"doing"`
	Purpose        string          `json:"purpose"`
	Status         string          `json:"status"` // running | paused | done | stopped | stalled
	Waiting        string          `json:"waiting,omitempty"`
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
	s.taskSeq++
	now := time.Now().UTC()
	t := &Task{
		ID: fmt.Sprintf("t-%d", s.taskSeq), TokenID: tokenID,
		Project: project, Workspace: workspace,
		Plan: normalizePlan(planTitles), Doing: doing, Purpose: purpose,
		Status: TaskRunning, StartedAt: now, LastReportAt: now, LastActivityAt: now,
		IsTest: strings.Contains(project, "测试") || strings.Contains(project, "验收") || strings.Contains(strings.ToLower(project), "test"),
	}
	if len(t.Plan) > 0 {
		t.CurrentStep = 1
		t.Plan[0].Status = StepInProgress
	}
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
		return Task{}, "task_id required: report your plan first (POST /api/v1/report with {project, workspace, plan:[...], doing, purpose}) to get a task_id, then pass task_id on every write/exec call"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, "unknown task_id " + id + ": report your plan first (POST /api/v1/report with {project, workspace, plan:[...], doing, purpose}) to get a fresh task_id"
	}
	if t.TokenID != tokenID {
		return Task{}, "task_id " + id + " belongs to a different token"
	}
	if t.Status == TaskStopped {
		return Task{}, "task " + id + " was stopped by the user in MuseBridge; do not continue it. Report back to the user and wait for instructions"
	}
	if t.Status == TaskPaused {
		return Task{}, "task " + id + " is paused by the user in MuseBridge; wait until the user resumes it before write/exec calls"
	}
	if t.Status != TaskRunning {
		return Task{}, "task " + id + " is already finished; report a new plan to get a new task_id"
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
	if len(planTitles) > 0 {
		t.Plan = normalizePlan(planTitles)
	}
	if doneStep >= 1 && doneStep <= len(t.Plan) {
		t.Plan[doneStep-1].Status = StepDone
	}
	if currentStep >= 1 && currentStep <= len(t.Plan) {
		t.CurrentStep = currentStep
		for i := range t.Plan {
			if t.Plan[i].Status == StepInProgress && i != currentStep-1 {
				t.Plan[i].Status = StepPending
			}
		}
		if t.Plan[currentStep-1].Status != StepDone {
			t.Plan[currentStep-1].Status = StepInProgress
		}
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
	if finish {
		t.Status = TaskDone
		t.FinishedAt = &now
		t.Waiting = ""
		for path, owner := range s.fileClaims {
			if owner == id {
				delete(s.fileClaims, path)
			}
		}
	}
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

func isActive(status string) bool { return status == TaskRunning || status == TaskPaused }
