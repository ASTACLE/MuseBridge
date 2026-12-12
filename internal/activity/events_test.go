package activity

import "testing"

func TestPerTaskEventsSurviveLongTaskAndReload(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	a := s.StartTask("tok", "长任务甲", "w1", []string{"第一步"}, "正在做", "验证")
	b := s.StartTask("tok", "并行任务乙", "w2", []string{"第一步"}, "正在做", "验证")
	for i := 0; i < 350; i++ {
		s.Record(Event{TokenID: "tok", TaskID: a.ID, Tool: "read", Target: "a.txt", Status: "ok"})
	}
	s.Record(Event{TokenID: "tok", TaskID: b.ID, Tool: "read", Target: "b.txt", Status: "ok"})
	events, total := s.EventsPage(a.ID, 0, 0)
	if total != 350 || len(events) != 350 {
		t.Fatalf("long task events: total=%d len=%d, want 350 (head must survive past 300)", total, len(events))
	}
	page, _ := s.EventsPage(a.ID, 300, 10)
	if len(page) != 10 || page[0].ID != events[300].ID {
		t.Fatalf("pagination wrong: %+v", page)
	}
	bEvents, bTotal := s.EventsPage(b.ID, 0, 0)
	if bTotal != 1 || bEvents[0].Target != "b.txt" {
		t.Fatalf("parallel task cross-talk: %+v", bEvents)
	}
	s2 := NewStore(dir)
	if _, total := s2.EventsPage(a.ID, 0, 0); total != 350 {
		t.Fatalf("after reload from events.jsonl: total=%d, want 350", total)
	}
}
