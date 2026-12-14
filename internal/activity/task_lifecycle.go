package activity

import (
	"fmt"
	"strings"
	"time"
)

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
			// Re-reporting the plan must not undo a user pause or
			// a waiting-for-confirmation state: only the user
			// (resume / confirm) releases those. Other states
			// (running/stalled/closeable) resume as before.
			if dup.Status != TaskPaused && dup.Status != TaskWaiting {
				dup.Status = TaskRunning
				dup.Waiting = ""
				dup.WaitingReason = ""
				dup.WaitingSince = nil
				dup.WaitingAutoAt = nil
			}
			dup.FinishedAt = nil
			dup.LastReportAt = now
			dup.LastActivityAt = now
			normalizeCurrentStep(dup)
			enforceOneInProgress(dup)
			dup.CallsSincePlanUpdate = 0
			s.bumpLocked()
			s.persistLocked()
			out := cloneTask(dup)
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
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t)
}

// TaskByID returns a copy of one task.
func (s *Store) TaskByID(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	return cloneTask(t), true
}

// ValidateTask checks a task id for a write/exec call: it must
// exist, belong to the calling token, still be running, and its
// purpose report must be fresh under the current mode. The error
// text teaches the agent how to recover.
// ValidateTaskCoded also returns a structured reason code and
// the human next step, so blocked events never need substring
// guessing in the UI.
func (s *Store) ValidateTaskCoded(id, tokenID string) (Task, string, string, string) {
	if strings.TrimSpace(id) == "" {
		return Task{}, "还没领任务，写/执行被拦。下一步：先 POST /api/v1/report，body 示例 {\"project\":\"项目名\",\"workspace\":\"工作区目录\",\"plan\":[\"第一步\",\"第二步\"],\"doing\":\"正在做什么\",\"purpose\":\"为什么做\"}，拿到返回的 task_id 后，把 task_id 加到刚才这次写/执行调用里重试；之后每次写/执行都带同一个 task_id", "no_task", "先报计划领任务编号，再带编号重试"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, "task_id " + id + " 不存在。下一步：POST /api/v1/report 重新报计划 {\"project\":\"项目名\",\"workspace\":\"工作区目录\",\"plan\":[\"第一步\",\"第二步\"],\"doing\":\"正在做什么\",\"purpose\":\"为什么做\"} 领新 task_id，再带新 task_id 重试刚才这次调用", "unknown_task", "重新报计划领新编号"
	}
	if t.TokenID != tokenID {
		return Task{}, "task_id " + id + " belongs to a different token", "wrong_token", "用自己的任务编号"
	}
	if t.Status == TaskStopped {
		return Task{}, "task " + id + " was stopped by the user in MuseBridge; do not continue it. Report back to the user and wait for instructions", "stopped", "等你重新下指令"
	}
	if t.Status == TaskWaiting {
		if t.WaitingAutoAt != nil {
			return Task{}, "任务在等自动放行（已授权项目自动继续已开启），倒计时结束后再重试；不要停下回合，等几秒重试刚才这次调用", "waiting_auto", "等倒计时结束自动放行"
		}
		return Task{}, "任务在等用户确认：" + t.WaitingReason + "。先向用户说明等什么、请用户回复「确认继续」，用户确认后 POST /api/v1/report 带 {task_id:\"" + id + "\", waiting:false} 再重试", "waiting", "等你确认继续"
	}
	if t.Status == TaskPaused {
		return Task{}, "task " + id + " is paused by the user in MuseBridge; wait until the user resumes it before write/exec calls", "paused", "等你恢复任务"
	}
	if t.Status != TaskRunning {
		return Task{}, "任务 " + id + " 已结束。下一步：POST /api/v1/report 报新计划领新 task_id，再带新 task_id 重试刚才这次调用", "finished", "报新计划领新编号"
	}
	if len(t.Plan) > 0 {
		allDone := true
		for _, st := range t.Plan {
			if st.Status != StepDone {
				allDone = false
			}
		}
		if allDone {
			return Task{}, "plan all done but task not finished: POST /api/v1/report with {task_id:\"" + id + "\", finish:true} to close it, or report a new plan step first", "plan_done_no_finish", "报完成收尾或加新步骤"
		}
	}
	if len(t.Plan) > 0 && t.CallsSincePlanUpdate >= PlanStaleAfterCalls {
		cur := t.CurrentStep
		title := ""
		if cur >= 1 && cur <= len(t.Plan) {
			title = t.Plan[cur-1].Title
		}
		return Task{}, fmt.Sprintf("计划太久没更新：已连续 %d 次工具调用没更新计划清单，写/执行先拦下。下一步：POST /api/v1/report 更新计划，例如 {\"task_id\":\"%s\",\"doing\":\"正在做什么\",\"purpose\":\"为什么做\",\"done_step\":%d,\"current_step\":%d}（当前步是第 %d 步「%s」；这步做完了就把 done_step/current_step 往后推，还在做这步就原样报 current_step 确认），更新完再重试刚才这次调用", t.CallsSincePlanUpdate, id, cur, cur, cur, title), "plan_stale", "先更新计划清单再重试"
	}
	if time.Since(t.LastReportAt) > s.reportTTLLocked() {
		return Task{}, "task purpose report expired: POST /api/v1/report with {task_id:\"" + id + "\", doing, purpose} before write/exec calls", "report_expired", "先刷新汇报再重试"
	}
	return cloneTask(t), "", "", ""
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
	t.LastProgressAt = &now
	if doneStep >= 1 || t.CurrentStep != oldStep || finish {
		// A completed step resets the churn window: change volume
		// is judged per step, not per task lifetime.
		t.ChurnFiles, t.ChurnLines = 0, 0
	}
	clearStallFeedbackLocked(t)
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
		// A finished task does not need the "report your delay"
		// stall feedback delivered in this same response.
		dropStallDirectiveLocked(t)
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
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t), true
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
		s.bumpLocked()
	}
}

// SetTaskCheckpoint attaches checkpoint info after task start.
func (s *Store) SetTaskCheckpoint(id string, cp CheckpointInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok {
		c := cp
		t.Checkpoint = &c
		s.bumpLocked()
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
		s.bumpLocked()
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

// SetTaskInstruction stores the user's original instruction once
// (first non-empty wins, so later reports cannot rewrite it).
func (s *Store) SetTaskInstruction(id, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok && t.Instruction == "" && text != "" {
		t.Instruction = text
		s.bumpLocked()
		s.persistLocked()
	}
}

// AppendFollowUpInstruction records a later user instruction in
// the same task (2026-12-14): returns true when it is new and
// should enter the stream as a user bubble. The original
// instruction and exact repeats are not re-bubbled.
func (s *Store) AppendFollowUpInstruction(id, text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok || text == "" || text == t.Instruction {
		return false
	}
	for _, f := range t.FollowUps {
		if f == text {
			return false
		}
	}
	t.FollowUps = append(t.FollowUps, text)
	s.bumpLocked()
	s.persistLocked()
	return true
}

// ValidateTask is ValidateTaskCoded without the reason code.
func (s *Store) ValidateTask(id, tokenID string) (Task, string) {
	t, why, _, _ := s.ValidateTaskCoded(id, tokenID)
	return t, why
}
