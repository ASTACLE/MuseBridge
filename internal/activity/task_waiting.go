package activity

import (
	"strings"
	"time"
)

const StalledAfter = 5 * time.Minute

// CloseableAfter: idle this long, a stalled task is closeable
// (history, clearable, never shown as running).
const CloseableAfter = time.Hour

func (s *Store) sweepStalledLocked(now time.Time) {
	changed := s.sweepStallFeedbackLocked(now)
	for id, t := range s.tasks {
		if t.Status == TaskWaiting {
			// Explicit wait: never reclassified as stalled. Only
			// the auto-continue countdown can release it here;
			// otherwise it stays visibly waiting for the user.
			if t.WaitingAutoAt != nil && !now.Before(*t.WaitingAutoAt) {
				reason := t.WaitingReason
				// Effective time is the countdown expiry, not
				// whenever this sweep happens to run (snapshot
				// poll): the note is a stream event stamped
				// with it, so it sorts into the feedback flow
				// where it took effect — never a pinned banner
				// above the stream (2026-12-15 user order), and
				// it survives finish/restart like any event.
				effectiveAt := *t.WaitingAutoAt
				clearWaitingLocked(t, now)
				t.Status = TaskRunning
				t.LastReportAt = now
				t.LastActivityAt = now
				t.AutoNote = "已自动继续（已授权项目自动继续）：" + reason
				s.nextID++
				s.appendEventLocked(Event{
					ID: s.nextID, At: effectiveAt, TokenID: t.TokenID, TaskID: t.ID,
					Tool: "auto-continue", Category: "auto-continue", Status: "ok", Source: "system",
					Target: t.AutoNote,
				})
				changed = true
			}
			continue
		}
		if t.Status == TaskStalled && now.Sub(t.LastSeenAt()) > CloseableAfter {
			t.Status = TaskCloseable
			changed = true
			continue
		}
		if t.Status == TaskRunning && now.Sub(t.LastSeenAt()) > StalledAfter {
			if t.IsTest {
				delete(s.tasks, id)
				delete(s.eventsByTask, id)
				for path, owner := range s.fileClaims {
					if owner == id {
						delete(s.fileClaims, path)
					}
				}
				changed = true
				continue
			}
			t.Status = TaskStalled
			if now.Sub(t.LastSeenAt()) > CloseableAfter {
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
		s.bumpLocked()
		s.persistLocked()
	}
}

// tasksSnapshotLocked returns tasks newest-first (running first).
func (s *Store) tasksSnapshotLocked() []Task {
	s.sweepStalledLocked(time.Now().UTC())
	out := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		enforceOneInProgress(t)
		out = append(out, cloneTask(t))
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
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t), true, armed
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
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t), true
}

// backfillAutoNoteEventsLocked converts a pre-event AutoNote
// (scalar on the task, no timestamp, rendered as a pinned
// banner) into the stream event it should have been, so
// history tasks opened after the fix show the note in place
// instead of losing it. The effective time is recovered from
// the matching "等待确认（将自动继续）" directive event plus
// the countdown; with no anchor left, last activity is the
// closest honest stamp. Exact-target match makes it idempotent
// across restarts. Called on load, before event compaction
// rewrites events.jsonl, so the backfilled event persists.
func (s *Store) backfillAutoNoteEventsLocked() {
	for _, t := range s.tasks {
		if t.AutoNote == "" {
			continue
		}
		reason := strings.TrimPrefix(t.AutoNote, "已自动继续（已授权项目自动继续）：")
		at := t.LastActivityAt
		if at.IsZero() {
			at = t.StartedAt
		}
		found := false
		for _, e := range s.eventsByTask[t.ID] {
			if e.Category == "auto-continue" && e.Target == t.AutoNote {
				found = true
				break
			}
			if e.Category == "directive" && e.Target == "等待确认（将自动继续）："+reason {
				at = e.At.Add(AutoContinueDelay)
			}
		}
		if found {
			continue
		}
		s.nextID++
		s.ingestLoadedLocked(Event{
			ID: s.nextID, At: at, TokenID: t.TokenID, TaskID: t.ID,
			Tool: "auto-continue", Category: "auto-continue", Status: "ok", Source: "system",
			Target: t.AutoNote,
		})
	}
}
