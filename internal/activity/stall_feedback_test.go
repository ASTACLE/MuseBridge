package activity

import (
	"testing"
	"time"
)

// Silent running task: feedback queues once a minute with a real
// directive + counter; activity clears both; waiting/paused never
// count; counter survives a store reload (persisted on the task).
func TestStallFeedbackCountsAndClears(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	task := s.StartTask("tok", "卡住项目", "ws", []string{"一步"}, "做", "验")
	now := time.Now().UTC()
	s.mu.Lock()
	s.tasks[task.ID].LastActivityAt = now.Add(-4 * time.Minute)
	changed := s.sweepStallFeedbackLocked(now)
	s.mu.Unlock()
	if !changed {
		t.Fatal("first silent sweep should queue feedback")
	}
	got, _ := s.TaskByID(task.ID)
	if got.StallFeedbackCount != 1 {
		t.Fatalf("count=%d want 1", got.StallFeedbackCount)
	}
	dirs := s.PendingDirectives(task.ID)
	if len(dirs) != 1 || dirs[0].Source != stallDirectiveSource {
		t.Fatalf("stall directive not really queued: %+v", dirs)
	}
	// Same minute: no double count.
	s.mu.Lock()
	s.sweepStallFeedbackLocked(now.Add(30 * time.Second))
	s.mu.Unlock()
	got, _ = s.TaskByID(task.ID)
	if got.StallFeedbackCount != 1 {
		t.Fatalf("count=%d want still 1 within the minute", got.StallFeedbackCount)
	}
	// Next silent minute: count 2, still one pending directive.
	s.mu.Lock()
	s.sweepStallFeedbackLocked(now.Add(61 * time.Second))
	s.mu.Unlock()
	got, _ = s.TaskByID(task.ID)
	if got.StallFeedbackCount != 2 || len(s.PendingDirectives(task.ID)) != 1 {
		t.Fatalf("count=%d dirs=%d want 2/1", got.StallFeedbackCount, len(s.PendingDirectives(task.ID)))
	}
	// Persisted across reload (snapshot sweep persists on change).
	s.mu.Lock()
	s.persistLocked()
	s.mu.Unlock()
	s2 := NewStore(dir)
	got2, ok := s2.TaskByID(task.ID)
	if !ok || got2.StallFeedbackCount != 2 {
		t.Fatalf("count not persisted: ok=%v count=%d", ok, got2.StallFeedbackCount)
	}
	// Real activity clears the counter but KEEPS the queued
	// directive: the report/tool call is the delivery point, and
	// deleting it here made "已向 Muse 反馈" a lie (review blocker).
	s.Record(Event{TokenID: "tok", TaskID: task.ID, Tool: "read", Status: "ok"})
	got, _ = s.TaskByID(task.ID)
	if got.StallFeedbackCount != 0 || len(s.PendingDirectives(task.ID)) != 1 {
		t.Fatalf("activity clears count, keeps directive: count=%d dirs=%d", got.StallFeedbackCount, len(s.PendingDirectives(task.ID)))
	}
	// TakeDirectives (called right after UpdateTask in the handler)
	// actually delivers it, exactly once.
	taken := s.TakeDirectives(task.ID)
	if len(taken) != 1 || taken[0].Source != stallDirectiveSource {
		t.Fatalf("stall feedback must be delivered: %+v", taken)
	}
	if len(s.PendingDirectives(task.ID)) != 0 {
		t.Fatal("directive must be gone after delivery")
	}
	// Waiting and paused never count.
	for _, status := range []string{TaskWaiting, "paused"} {
		s.mu.Lock()
		tk := s.tasks[task.ID]
		tk.Status = status
		tk.LastActivityAt = now.Add(-10 * time.Minute)
		s.sweepStallFeedbackLocked(now)
		s.mu.Unlock()
		got, _ = s.TaskByID(task.ID)
		if got.StallFeedbackCount != 0 {
			t.Fatalf("%s must not count, got %d", status, got.StallFeedbackCount)
		}
	}
}
