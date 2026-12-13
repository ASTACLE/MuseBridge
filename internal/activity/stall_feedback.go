package activity

import (
	"fmt"
	"time"
)

// stall_feedback.go: a running task silent for over a minute gets
// real feedback queued to its Muse, once a minute, with a
// persistent counter the UI shows ("已向 Muse 反馈 N 次").
//
// Root cause this fixes: the silence banner used to be computed
// in the frontend alone — it warned the user but told the agent
// nothing, so the only way to nudge was the user screenshotting
// into chat. Now the backend owns the counter and queues a
// directive through the existing delivery channel (forced at the
// agent's next report / tool call). Honest boundary: MB cannot
// wake a truly dead session; the directive waits in the channel.
// True stalls are claimed by the VM watchdog (recovery.go).
//
// Waiting/paused tasks never count: that is not being stuck.
// Any real activity clears the counter; the queued directive is
// still delivered at that report/tool call, then gone.

const StallFeedbackAfter = time.Minute
const StallFeedbackEvery = time.Minute

const stallDirectiveSource = "stall-feedback"

// clearStallFeedbackLocked resets the counter when activity
// resumes. The queued directive is deliberately KEPT: the report
// or tool call that just proved activity is exactly the delivery
// point (TakeDirectives runs right after UpdateTask), and deleting
// it here would make the banner's "已向 Muse 反馈" a lie — the
// feedback would never reach Muse. It is delivered once, then gone.
func clearStallFeedbackLocked(t *Task) bool {
	if t.StallFeedbackCount == 0 && t.StallFeedbackAt == nil {
		return false
	}
	t.StallFeedbackCount = 0
	t.StallFeedbackAt = nil
	return true
}

// dropStallDirectiveLocked removes an undelivered stall directive
// when the task leaves running: no delivery point remains.
func dropStallDirectiveLocked(t *Task) {
	kept := t.Directives[:0]
	for _, d := range t.Directives {
		if d.Source != stallDirectiveSource {
			kept = append(kept, d)
		}
	}
	t.Directives = kept
}

// sweepStallFeedbackLocked queues one feedback per silent minute.
// Runs on the gateway ticker (SweepStallFeedback) and from the
// snapshot sweep; the counter only moves when a directive is
// really queued and an event recorded — never from a UI timer.
func (s *Store) sweepStallFeedbackLocked(now time.Time) bool {
	changed := false
	for _, t := range s.tasks {
		if t.Status != TaskRunning {
			// Drop unconditionally: the counter may already have
			// been cleared by activity (e.g. a waiting report)
			// while the directive was still undelivered, and
			// gating the drop on the counter left dead data on
			// stopped tasks (independent re-review).
			before := len(t.Directives)
			if clearStallFeedbackLocked(t) {
				changed = true
			}
			dropStallDirectiveLocked(t)
			if len(t.Directives) != before {
				changed = true
			}
			continue
		}
		silentFor := now.Sub(t.LastActivityAt)
		if silentFor <= StallFeedbackAfter {
			if clearStallFeedbackLocked(t) {
				changed = true
			}
			continue
		}
		if t.StallFeedbackAt != nil && now.Sub(*t.StallFeedbackAt) < StallFeedbackEvery {
			continue
		}
		t.StallFeedbackCount++
		at := now
		t.StallFeedbackAt = &at
		text := fmt.Sprintf("MuseBridge 自动反馈（第 %d 次）：这个任务已超过 1 分钟没有汇报或动作，用户在任务页等着。请立刻在反馈流汇报延迟原因（在等什么、卡在哪、还要多久），或者继续有动作；每完成一个小动作至少每分钟报一次心跳，不要让页面报停滞而你其实在干活。", t.StallFeedbackCount)
		// One pending stall directive, refreshed in place: queueing
		// a new one every minute would flood delivery with copies.
		replaced := false
		for i := range t.Directives {
			if t.Directives[i].Source == stallDirectiveSource {
				t.Directives[i].Text = text
				t.Directives[i].At = now
				replaced = true
			}
		}
		if !replaced {
			t.Directives = append(t.Directives, Directive{Text: text, At: now, Source: stallDirectiveSource})
		}
		s.nextID++
		s.appendEventLocked(Event{
			ID: s.nextID, At: now, TokenID: t.TokenID, TaskID: t.ID,
			Tool: "directive", Category: "directive", Status: "ok",
			Target: fmt.Sprintf("已向 Muse 反馈 %d 次：任务超过 1 分钟没动静，要求汇报延迟原因或继续动作（反馈已排队，下次汇报/调工具时送达）", t.StallFeedbackCount),
		})
		changed = true
	}
	return changed
}

// SweepStallFeedback runs one stall-feedback pass. The gateway
// calls it on a ticker so feedback queues even while the window
// is hidden in the tray — UI polling stops then, and a snapshot-
// only sweep would never fire (found by independent review).
func (s *Store) SweepStallFeedback() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sweepStallFeedbackLocked(time.Now()) {
		s.persistLocked()
		s.bumpLocked()
	}
}
