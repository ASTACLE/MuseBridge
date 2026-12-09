package activity

import "testing"

func TestStartTaskIssuesIDAndPlan(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "proj", "proj-a", []string{"设计", "实现", "验证"}, "设计中", "定方案")
	if task.ID == "" {
		t.Fatal("no task id issued")
	}
	if task.CurrentStep != 1 || task.Plan[0].Status != StepInProgress {
		t.Fatalf("plan not started: %+v", task.Plan)
	}
	if _, why := s.ValidateTask(task.ID, "tok1"); why != "" {
		t.Fatalf("fresh task should validate: %s", why)
	}
}

func TestValidateTaskRejectsMissingUnknownAndForeign(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "p", "w", []string{"a"}, "doing", "why")
	if _, why := s.ValidateTask("", "tok1"); why == "" {
		t.Fatal("missing task_id must be rejected")
	}
	if _, why := s.ValidateTask("t-999", "tok1"); why == "" {
		t.Fatal("unknown task_id must be rejected")
	}
	if _, why := s.ValidateTask(task.ID, "tok2"); why == "" {
		t.Fatal("foreign token task must be rejected")
	}
	s.UpdateTask(task.ID, nil, 0, 0, "", "", true)
	if _, why := s.ValidateTask(task.ID, "tok1"); why == "" {
		t.Fatal("finished task must be rejected")
	}
}

func TestPlanChecklistTicks(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "p", "w", []string{"一", "二", "三"}, "一", "")
	updated, ok := s.UpdateTask(task.ID, nil, 2, 1, "二", "", false)
	if !ok {
		t.Fatal("update failed")
	}
	if updated.Plan[0].Status != StepDone || updated.Plan[1].Status != StepInProgress || updated.Plan[2].Status != StepPending {
		t.Fatalf("checklist wrong: %+v", updated.Plan)
	}
	if updated.CurrentStep != 2 {
		t.Fatalf("current step = %d", updated.CurrentStep)
	}
}

func TestSameWorkspaceWarning(t *testing.T) {
	s := NewStore(t.TempDir())
	s.StartTask("tok1", "a", "same-dir", []string{"x"}, "doing", "")
	second := s.StartTask("tok1", "b", "same-dir", []string{"y"}, "doing", "")
	if second.Warning == "" {
		t.Fatal("second task in same workspace must carry a warning")
	}
	third := s.StartTask("tok1", "c", "other-dir", []string{"z"}, "doing", "")
	if third.Warning != "" {
		t.Fatalf("different workspace should not warn: %s", third.Warning)
	}
}

func TestFileClaimConflictAndRelease(t *testing.T) {
	s := NewStore(t.TempDir())
	a := s.StartTask("tok1", "a", "w1", []string{"x"}, "doing", "")
	b := s.StartTask("tok1", "b", "w2", []string{"y"}, "doing", "")
	if _, ok := s.ClaimFile(a.ID, "/proj/main.go"); !ok {
		t.Fatal("first claim should succeed")
	}
	owner, ok := s.ClaimFile(b.ID, "/proj/main.go")
	if ok || owner != a.ID {
		t.Fatalf("second claim must be refused with owner, got ok=%v owner=%s", ok, owner)
	}
	if _, ok := s.ClaimFile(a.ID, "/proj/main.go"); !ok {
		t.Fatal("owner re-claim should succeed")
	}
	s.UpdateTask(a.ID, nil, 0, 0, "", "", true)
	if _, ok := s.ClaimFile(b.ID, "/proj/main.go"); !ok {
		t.Fatal("claim should release when owner finishes")
	}
}

func TestCategoryAndNeedsTask(t *testing.T) {
	if CategoryOf("write", "ok") != "write" || CategoryOf("exec", "ok") != "command" ||
		CategoryOf("read", "ok") != "read" || CategoryOf("write", "blocked") != "blocked" {
		t.Fatal("category mapping wrong")
	}
	if !NeedsTask("write") || !NeedsTask("exec") || NeedsTask("read") || NeedsTask("search") {
		t.Fatal("NeedsTask mapping wrong")
	}
}

func TestSnapshotCarriesTasksAndCategories(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "p", "w", []string{"a"}, "doing", "")
	s.Record(Event{TokenID: "tok1", TaskID: task.ID, Tool: "write", Target: "f.go", Status: "ok"})
	snap := s.Snapshot(10)
	if len(snap.Tasks) != 1 || snap.Tasks[0].ID != task.ID {
		t.Fatalf("snapshot tasks wrong: %+v", snap.Tasks)
	}
	if len(snap.Events) != 1 || snap.Events[0].Category != "write" || snap.Events[0].TaskID != task.ID {
		t.Fatalf("snapshot events wrong: %+v", snap.Events)
	}
}
