package activity

import "testing"

func TestDirectivePauseStopAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	task := s.StartTask("tok1", "proj", "ws", []string{"一步", "二步"}, "开工", "验证")
	if _, ok := s.AddDirective(task.ID, "先停下改方向"); !ok {
		t.Fatal("directive not queued")
	}
	dirs := s.TakeDirectives(task.ID)
	if len(dirs) != 1 || dirs[0].Text != "先停下改方向" {
		t.Fatalf("directives = %+v", dirs)
	}
	if len(s.TakeDirectives(task.ID)) != 0 {
		t.Fatal("directive delivered twice")
	}
	if _, ok := s.SetTaskControl(task.ID, "pause"); !ok {
		t.Fatal("pause failed")
	}
	if _, why := s.ValidateTask(task.ID, "tok1"); why == "" {
		t.Fatal("paused task validated")
	}
	if _, ok := s.SetTaskControl(task.ID, "resume"); !ok {
		t.Fatal("resume failed")
	}
	if _, why := s.ValidateTask(task.ID, "tok1"); why != "" {
		t.Fatalf("resumed task rejected: %s", why)
	}
	s.Record(Event{TokenID: "tok1", TaskID: task.ID, Tool: "write", Target: "a.txt", Status: "ok"})
	// Restart: new store over same dir restores task + events.
	s2 := NewStore(dir)
	got, ok := s2.TaskByID(task.ID)
	if !ok || got.Project != "proj" || len(got.Plan) != 2 {
		t.Fatalf("task not restored: %+v ok=%v", got, ok)
	}
	if len(s2.Snapshot(10).Events) == 0 {
		t.Fatal("events not restored")
	}
	if _, ok := s2.SetTaskControl(task.ID, "stop"); !ok {
		t.Fatal("stop failed")
	}
	if _, why := s2.ValidateTask(task.ID, "tok1"); why == "" {
		t.Fatal("stopped task validated")
	}
	// seq continues after restart, no id reuse
	t2 := s2.StartTask("tok1", "p2", "ws2", []string{"x"}, "做", "y")
	if t2.ID == task.ID {
		t.Fatal("task id reused after restart")
	}
}

func TestDeleteClearAndPauseTiming(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	a := s.StartTask("tok", "甲", "ws", []string{"一步"}, "做", "验")
	b := s.StartTask("tok", "????", "ws2", []string{"一步"}, "做", "验")
	if s.DeleteTask(a.ID) {
		t.Fatal("running task deleted")
	}
	s.SetTaskControl(a.ID, "pause")
	got, _ := s.TaskByID(a.ID)
	if got.PausedAt == nil {
		t.Fatal("PausedAt not set")
	}
	s.SetTaskControl(a.ID, "resume")
	got, _ = s.TaskByID(a.ID)
	if got.PausedAt != nil {
		t.Fatal("PausedAt not cleared on resume")
	}
	s.SetTaskControl(a.ID, "stop")
	s.UpdateTask(b.ID, nil, 0, 1, "", "", true)
	paused := s.StartTask("tok", "暂停中", "ws4", []string{"一步"}, "做", "验")
	s.SetTaskControl(paused.ID, "pause")
	if n := s.ClearFinishedTasks(); n != 2 {
		t.Fatalf("cleared %d, want 2", n)
	}
	if _, ok := s.TaskByID(a.ID); ok {
		t.Fatal("task survived clear")
	}
	if got, ok := s.TaskByID(paused.ID); !ok || got.Status != TaskPaused {
		t.Fatalf("paused task swept by clear: ok=%v status=%s", ok, got.Status)
	}
	// Checkpoint info (incl. untracked snapshot) persists.
	c := s.StartTask("tok", "丙", "ws3", []string{"一步"}, "做", "验")
	s.SetTaskCheckpoint(c.ID, CheckpointInfo{Kind: "stash", Ref: "abc", Undoable: true, RepoRoot: "/repo", Pathspec: ".", Untracked: []string{"keep.txt"}})
	s2 := NewStore(dir)
	got, ok := s2.TaskByID(c.ID)
	if !ok || got.Checkpoint == nil || !got.Checkpoint.Undoable || len(got.Checkpoint.Untracked) != 1 {
		t.Fatalf("checkpoint not persisted: %+v", got.Checkpoint)
	}
}

func TestApprovalModeTiers(t *testing.T) {
	s := NewStore(t.TempDir())
	if s.ApprovalMode() != ApprovalAsk {
		t.Fatalf("fresh default = %s, want ask", s.ApprovalMode())
	}
	if !s.SetApprovalMode(ApprovalFull) || s.ApprovalMode() != ApprovalFull || !s.AutoContinueOn() {
		t.Fatal("full tier not applied")
	}
	if s.SetApprovalMode("bogus") {
		t.Fatal("invalid tier accepted")
	}
	s.SetAutoContinue(false)
	if s.ApprovalMode() != ApprovalAsk {
		t.Fatal("legacy off must map to ask, never full")
	}
	s.SetAutoContinue(true)
	if s.ApprovalMode() != ApprovalAuto {
		t.Fatal("legacy on must map to auto")
	}
	if s.AutoContinueOn() {
		t.Fatal("auto mode must not countdown-release waits unreviewed")
	}
	// Sandbox stays separate from approval tier.
	if !s.SandboxOn() {
		t.Fatal("sandbox default must stay on across tier changes")
	}
}
