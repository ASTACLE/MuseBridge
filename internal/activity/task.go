package activity

import (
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
	// Scope: optional path prefixes this step declared it will
	// touch. Tool targets outside it are annotated as deviation
	// (item 1), never silently ignored.
	Scope []string `json:"scope,omitempty"`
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
	// Instruction is the user's original words, the stream anchor.
	Instruction string `json:"instruction,omitempty"`
	// FollowUps are later user instructions in the same task,
	// each rendered as its own user bubble in the stream.
	FollowUps []string `json:"follow_ups,omitempty"`
	Purpose   string   `json:"purpose"`
	Status    string   `json:"status"` // running | paused | done | stopped | stalled | waiting
	Waiting   string   `json:"waiting,omitempty"`
	// WaitingReason: why the agent is waiting for confirmation,
	// in plain Chinese, shown in the task-page banner.
	WaitingReason string `json:"waiting_reason,omitempty"`
	// WaitingSince freezes the elapsed clock while waiting.
	WaitingSince *time.Time `json:"waiting_since,omitempty"`
	// WaitingAutoAt: when auto-continue will release this wait
	// (only when the user enabled it and the wait is eligible).
	WaitingAutoAt *time.Time `json:"waiting_auto_at,omitempty"`
	// AutoNote records the last auto-continue release text.
	// Display source is the auto-continue stream event stamped
	// with the effective time (task_waiting.go), not this
	// scalar; it remains for log/legacy backfill matching.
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
	// Stall auto-recovery lease (phase 3).
	RecoveryCount      int        `json:"recovery_count,omitempty"`
	RecoveryLeaseUntil *time.Time `json:"recovery_lease_until,omitempty"`
	RecoveryEscalated  bool       `json:"recovery_escalated,omitempty"`
	// Stall feedback counter (stall_feedback.go): how many times
	// MB has queued feedback to this task's Muse during the
	// current silent spell. Persisted; cleared on any activity.
	StallFeedbackCount int        `json:"stall_feedback_count,omitempty"`
	StallFeedbackAt    *time.Time `json:"stall_feedback_at,omitempty"`
	// Local-work heartbeat (sentinel on the agent's machine):
	// real file changes prove local work that never passes the
	// gateway. Silence = now - max(LastActivityAt,
	// LastHeartbeatAt). Heartbeat never refreshes report gates.
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at,omitempty"`
	HeartbeatPhase  string     `json:"heartbeat_phase,omitempty"`
	HeartbeatDetail string     `json:"heartbeat_detail,omitempty"`
	HeartbeatFiles  int        `json:"heartbeat_files,omitempty"`
	// Multi-source liveness (signals.go): compute clock vs
	// progress clock; stall needs BOTH stale.
	LastComputeAt     *time.Time `json:"last_compute_at,omitempty"`
	LastProgressAt    *time.Time `json:"last_progress_at,omitempty"`
	HeartbeatCPUMs    int64      `json:"heartbeat_cpu_ms,omitempty"`
	HeartbeatIOBytes  int64      `json:"heartbeat_io_bytes,omitempty"`
	HeartbeatNetBytes int64      `json:"heartbeat_net_bytes,omitempty"`
	// Churn since last completed step (high-change-low-progress).
	ChurnFiles int `json:"churn_files,omitempty"`
	ChurnLines int `json:"churn_lines,omitempty"`
}

// cloneTask deep-copies a task: plan steps (with their scope
// slices), follow-ups, directives, the checkpoint pointer and
// every time pointer. Store methods hand tasks to handlers that
// marshal them after the store lock is released, while report
// handling keeps mutating the stored task in place (plan step
// statuses above all) — a shallow copy shares those slices, so
// the marshal raced the mutation and callers could rewrite
// stored state through the copy. Every task leaving the store
// goes through here.
func cloneTask(t *Task) Task {
	if t == nil {
		return Task{}
	}
	out := *t
	if t.Plan != nil {
		out.Plan = make([]PlanStep, len(t.Plan))
		for i, st := range t.Plan {
			out.Plan[i] = st
			out.Plan[i].Scope = append([]string(nil), st.Scope...)
		}
	}
	out.FollowUps = append([]string(nil), t.FollowUps...)
	out.Directives = append([]Directive(nil), t.Directives...)
	if t.Checkpoint != nil {
		cp := *t.Checkpoint
		cp.Untracked = append([]string(nil), t.Checkpoint.Untracked...)
		out.Checkpoint = &cp
	}
	cloneTime := func(p *time.Time) *time.Time {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	out.WaitingSince = cloneTime(t.WaitingSince)
	out.WaitingAutoAt = cloneTime(t.WaitingAutoAt)
	out.FinishedAt = cloneTime(t.FinishedAt)
	out.PausedAt = cloneTime(t.PausedAt)
	out.RecoveryLeaseUntil = cloneTime(t.RecoveryLeaseUntil)
	out.StallFeedbackAt = cloneTime(t.StallFeedbackAt)
	out.LastHeartbeatAt = cloneTime(t.LastHeartbeatAt)
	out.LastComputeAt = cloneTime(t.LastComputeAt)
	out.LastProgressAt = cloneTime(t.LastProgressAt)
	return out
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
