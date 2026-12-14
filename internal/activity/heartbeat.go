package activity

import "time"

// heartbeat.go: local-work heartbeat + stall false-alarm stats.
//
// Root cause of the old false yellow banner: silence was judged
// only by gateway activity, but most agent work (reading/editing
// local files, running tests, subagents, long thinking) never
// passes the gateway. The sentinel on the agent's machine watches
// the project directory and reports REAL file changes here; that
// is evidence, not the agent's say-so. A heartbeat with no file
// changes is not accepted as proof of work (files<=0 still
// records phase for display but does not move the silence clock
// unless it carries changes) — a bare timer must not fake life.
//
// Heartbeat deliberately does NOT refresh LastReportAt or the
// plan-staleness counter: report gates stay honest.

// StallStats is the false-alarm accounting entry point.
// FalseAlarms counts feedback episodes where a sentinel heartbeat
// with real file changes arrived while feedback was already
// counting — i.e. the agent WAS working locally and MB cried
// wolf. Rate = FalseAlarms / Episodes.
type StallStats struct {
	Episodes      int `json:"episodes"`
	FeedbackTotal int `json:"feedback_total"`
	FalseAlarms   int `json:"false_alarms"`
	Heartbeats    int `json:"heartbeats"`
}

// LastSeenAt is the newest proof of life: gateway activity or a
// local-work heartbeat, whichever is later.
func (t *Task) LastSeenAt() time.Time {
	if t.LastHeartbeatAt != nil && t.LastHeartbeatAt.After(t.LastActivityAt) {
		return *t.LastHeartbeatAt
	}
	return t.LastActivityAt
}

// Heartbeat records one sentinel report. files is how many real
// files changed since the sentinel's last report; detail is a
// short human line. Returns false for unknown task / wrong token
// handled by caller. Pending directives ride back so steering is
// delivered even during long local work.
func (s *Store) Heartbeat(taskID, phase, detail string, files int) (Task, []Directive, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[taskID]
	if !ok {
		return Task{}, nil, false
	}
	now := time.Now().UTC()
	s.stallStats.Heartbeats++
	if phase != "" {
		t.HeartbeatPhase = phase
	}
	if detail != "" {
		t.HeartbeatDetail = detail
	}
	if files > 0 {
		if t.StallFeedbackCount > 0 {
			// Feedback was already counting, yet real local
			// changes exist: that episode was a false alarm.
			s.stallStats.FalseAlarms++
		}
		t.LastHeartbeatAt = &now
		t.HeartbeatFiles = files
		clearStallFeedbackLocked(t)
	}
	// Peek, never consume: the sentinel cannot deliver steering
	// to the agent; directives stay queued for its next report.
	dirs := append([]Directive(nil), t.Directives...)
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t), dirs, true
}

// StallStats returns the false-alarm counters.
func (s *Store) StallStats() StallStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stallStats
}
