package activity

import (
	"testing"
	"time"
)

// Three states: 1-3min silent = hint only (no count/directive/
// event); >=3min formal feedback; heartbeat with real file
// changes clears it and counts the episode as a false alarm;
// bare heartbeat (no changes) must NOT fake life — an injected
// sleep with no output still gets detected, never fake-green.
func TestThreeStateAndHeartbeat(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok", "本地干活项目", "ws", []string{"一步"}, "做", "验")
	now := time.Now().UTC()
	setSilent := func(d time.Duration) {
		s.mu.Lock()
		s.tasks[task.ID].LastActivityAt = now.Add(-d)
		s.tasks[task.ID].LastHeartbeatAt = nil
		s.mu.Unlock()
	}
	// 2 minutes: hint zone, nothing queued.
	setSilent(2 * time.Minute)
	s.mu.Lock()
	s.sweepStallFeedbackLocked(now)
	s.mu.Unlock()
	got, _ := s.TaskByID(task.ID)
	if got.StallFeedbackCount != 0 || len(s.PendingDirectives(task.ID)) != 0 {
		t.Fatalf("hint zone must not count/queue: count=%d dirs=%d", got.StallFeedbackCount, len(s.PendingDirectives(task.ID)))
	}
	// Bare heartbeat (sleep, no file change): still detected.
	if _, _, ok := s.Heartbeat(task.ID, "long-tool", "sleep 无输出", 0); !ok {
		t.Fatal("heartbeat should be accepted")
	}
	setSilent(4 * time.Minute)
	s.mu.Lock()
	s.sweepStallFeedbackLocked(now)
	s.mu.Unlock()
	got, _ = s.TaskByID(task.ID)
	if got.StallFeedbackCount != 1 {
		t.Fatalf("injected stall must be detected, count=%d", got.StallFeedbackCount)
	}
	// System event tagged, exactly one per episode.
	evs, _ := s.EventsPage(task.ID, 0, 0)
	sys := 0
	for _, e := range evs {
		if e.Source == stallDirectiveSource {
			sys++
		}
		if e.Category == "directive" && e.Source == "" {
			t.Fatalf("new directive event without source: %+v", e)
		}
	}
	if sys != 1 {
		t.Fatalf("system events=%d want 1", sys)
	}
	// Real local changes arrive: clears + false alarm counted.
	if _, _, ok := s.Heartbeat(task.ID, "local-work", "改了 3 个文件", 3); !ok {
		t.Fatal("heartbeat ok")
	}
	got, _ = s.TaskByID(task.ID)
	if got.StallFeedbackCount != 0 || got.LastHeartbeatAt == nil {
		t.Fatalf("heartbeat must clear feedback: %+v", got)
	}
	st := s.StallStats()
	if st.Episodes != 1 || st.FalseAlarms != 1 || st.FeedbackTotal != 1 {
		t.Fatalf("stats=%+v want episodes/false/total 1/1/1", st)
	}
	// Fresh heartbeat suppresses feedback even if gateway silent.
	s.mu.Lock()
	s.tasks[task.ID].LastActivityAt = now.Add(-10 * time.Minute)
	hb := now.Add(-30 * time.Second)
	s.tasks[task.ID].LastHeartbeatAt = &hb
	s.sweepStallFeedbackLocked(now)
	s.mu.Unlock()
	got, _ = s.TaskByID(task.ID)
	if got.StallFeedbackCount != 0 {
		t.Fatalf("fresh heartbeat must suppress feedback, count=%d", got.StallFeedbackCount)
	}
	// User directive does not refresh silence clock.
	before := got.LastActivityAt
	if _, ok := s.AddDirective(task.ID, "换个方向"); !ok {
		t.Fatal("directive ok")
	}
	got, _ = s.TaskByID(task.ID)
	if !got.LastActivityAt.Equal(before) {
		t.Fatal("user directive must not refresh LastActivityAt")
	}
	if dirs := s.PendingDirectives(task.ID); len(dirs) == 0 || dirs[len(dirs)-1].Source != "user" {
		t.Fatalf("user directive source wrong: %+v", dirs)
	}
}
