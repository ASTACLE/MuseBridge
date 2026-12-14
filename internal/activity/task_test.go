package activity

import (
	"testing"
	"time"
)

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

func TestRecordWithoutTaskIDIsNotGuessed(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "p", "w", []string{"a"}, "doing", "")
	_ = task
	// No guessing (2026-12-13): without task_id the event belongs
	// to no task; helpers inject the real id instead.
	s.Record(Event{TokenID: "tok1", Tool: "read", Target: "DESIGN.md", Status: "ok"})
	snap := s.Snapshot(10)
	if len(snap.Events) != 1 || snap.Events[0].TaskID == task.ID {
		t.Fatalf("event without task_id must not be guessed: %+v", snap.Events)
	}
}

func TestStalledSweepFreezesAndCleansTestTasks(t *testing.T) {
	s := &Store{tasks: map[string]*Task{}, fileClaims: map[string]string{}}
	real := s.StartTask("tok", "真实项目", "ws", []string{"第一步"}, "干活", "目的")
	test := s.StartTask("tok", "验收测试", "ws2", []string{"第一步"}, "干活", "目的")
	s.mu.Lock()
	old := time.Now().UTC().Add(-42 * time.Minute)
	s.tasks[real.ID].LastActivityAt = old
	s.tasks[test.ID].LastActivityAt = old
	s.fileClaims["a.txt"] = real.ID
	s.mu.Unlock()
	snap := s.Snapshot(10)
	if len(snap.Tasks) != 1 || snap.Tasks[0].Status != TaskStalled {
		t.Fatalf("want one stalled task, got %+v", snap.Tasks)
	}
	if snap.Tasks[0].FinishedAt == nil || !snap.Tasks[0].FinishedAt.Equal(old) {
		t.Fatalf("clock must freeze at last activity, got %v", snap.Tasks[0].FinishedAt)
	}
	if len(s.fileClaims) != 0 {
		t.Fatalf("claims must be released, got %v", s.fileClaims)
	}
	// heartbeat revives a stalled task
	if _, ok := s.UpdateTask(real.ID, nil, 0, 0, "继续干活", "目的", false); !ok {
		t.Fatal("revive failed")
	}
	if got, _ := s.TaskByID(real.ID); got.Status != TaskRunning || got.FinishedAt != nil {
		t.Fatalf("want revived running, got %+v", got)
	}
}

func TestPurposeChangeAutoTicksPreviousStep(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "测网速", "speedtest", []string{"查看电脑环境", "写测速程序源码", "验证编译", "打包 exe", "验证 exe"}, "查看电脑目录和环境，准备做测速程序", "摸清环境")
	// Agent only reports new doing/purpose, no done_step/current_step.
	upd, _ := s.UpdateTask(task.ID, nil, 0, 0, "写测速程序源码", "实现测速界面", false)
	if upd.Plan[0].Status != StepDone || upd.CurrentStep != 2 || upd.Plan[1].Status != StepInProgress {
		t.Fatalf("purpose change must auto-tick previous step: %+v cur=%d", upd.Plan, upd.CurrentStep)
	}
	upd, _ = s.UpdateTask(task.ID, nil, 0, 0, "更新测速程序并重新打包验证界面", "打包验证", false)
	if upd.Plan[1].Status != StepDone || upd.CurrentStep != 3 {
		t.Fatalf("matching later step must tick all before it: %+v cur=%d", upd.Plan, upd.CurrentStep)
	}
	upd, _ = s.UpdateTask(task.ID, nil, 0, 0, "", "", true)
	for i, st := range upd.Plan {
		if st.Status != StepDone {
			t.Fatalf("finish must tick all steps, step %d = %s", i+1, st.Status)
		}
	}
	if upd.Status != TaskDone {
		t.Fatalf("finish status = %s", upd.Status)
	}
}

func TestSameAccountSameProjectReusesTask(t *testing.T) {
	s := NewStore(t.TempDir())
	a := s.StartTask("tok1", "测网速", "speedtest", []string{"第一步", "第二步"}, "做第一步", "目的")
	s.UpdateTask(a.ID, nil, 2, 1, "做第二步", "目的二", false)
	b := s.StartTask("tok1", "测网速", "speedtest", []string{"第一步", "第二步"}, "继续第二步", "目的二")
	if b.ID != a.ID || !b.Reused {
		t.Fatalf("same account+project must reuse task, got %s vs %s reused=%v", b.ID, a.ID, b.Reused)
	}
	if b.Plan[0].Status != StepDone {
		t.Fatalf("reuse must preserve done steps: %+v", b.Plan)
	}
	if snap := s.Snapshot(10); len(snap.Tasks) != 1 {
		t.Fatalf("duplicate tasks must merge to one, got %d", len(snap.Tasks))
	}
	c := s.StartTask("tok2", "测网速", "speedtest", []string{"第一步"}, "做", "目的")
	if c.ID == a.ID {
		t.Fatal("different account must not reuse")
	}
}

func TestPlanStaleAfterThreeCallsBlocksWrite(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "项目", "w", []string{"第一步", "第二步"}, "做第一步", "目的")
	for i := 0; i < 3; i++ {
		if _, why := s.ValidateTask(task.ID, "tok1"); why != "" {
			t.Fatalf("call %d must pass: %s", i+1, why)
		}
		s.Record(Event{TokenID: "tok1", TaskID: task.ID, Tool: "write", Status: "ok"})
	}
	if _, why := s.ValidateTask(task.ID, "tok1"); why == "" {
		t.Fatal("4th write/exec after 3 calls without plan update must be blocked")
	}
	// Plain doing/purpose refresh does not reset the counter.
	s.UpdateTask(task.ID, nil, 0, 0, "做第一步", "目的", false)
	if _, why := s.ValidateTask(task.ID, "tok1"); why == "" {
		t.Fatal("plain report must not clear plan staleness")
	}
	// Explicit plan update (confirm current step) clears it.
	s.UpdateTask(task.ID, nil, 1, 0, "还在做第一步", "目的", false)
	if _, why := s.ValidateTask(task.ID, "tok1"); why != "" {
		t.Fatalf("plan update must unblock: %s", why)
	}
	// Auto-tick advancement also counts as a plan update.
	for i := 0; i < 3; i++ {
		s.Record(Event{TokenID: "tok1", TaskID: task.ID, Tool: "exec", Status: "ok"})
	}
	upd, _ := s.UpdateTask(task.ID, nil, 0, 0, "做第二步", "新目的", false)
	if upd.CurrentStep != 2 || upd.Plan[0].Status != StepDone {
		t.Fatalf("auto-tick fallback must still advance: %+v", upd.Plan)
	}
	if _, why := s.ValidateTask(task.ID, "tok1"); why != "" {
		t.Fatalf("auto-tick must unblock: %s", why)
	}
}

func TestExactlyOneInProgressInvariant(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "项目", "w", []string{"一", "二", "三"}, "做一", "目的")
	count := func(tk Task) int {
		n := 0
		for _, st := range tk.Plan {
			if st.Status == StepInProgress {
				n++
			}
		}
		return n
	}
	if count(task) != 1 {
		t.Fatalf("start: want exactly one in_progress, got %+v", task.Plan)
	}
	// Corrupt the plan (two in_progress), snapshot must repair it.
	s.mu.Lock()
	s.tasks[task.ID].Plan[1].Status = StepInProgress
	s.tasks[task.ID].Plan[2].Status = StepInProgress
	s.mu.Unlock()
	snap := s.Snapshot(10)
	if count(snap.Tasks[0]) != 1 || snap.Tasks[0].Plan[0].Status != StepInProgress {
		t.Fatalf("snapshot must repair to exactly one in_progress: %+v", snap.Tasks[0].Plan)
	}
	upd, _ := s.UpdateTask(task.ID, nil, 3, 2, "做三", "目的", false)
	if count(upd) != 1 || upd.Plan[2].Status != StepInProgress {
		t.Fatalf("update: want exactly one in_progress at step 3: %+v", upd.Plan)
	}
	upd, _ = s.UpdateTask(task.ID, nil, 0, 0, "", "", true)
	if count(upd) != 0 {
		t.Fatalf("finished plan must have no in_progress: %+v", upd.Plan)
	}
}

func TestWaitingConfirmExplicitAndAutoRelease(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok", "项目", "MuseBridge-repo", []string{"第一步", "第二步"}, "第一步", "做事")
	// Manual wait: explicit status, not stalled even after long idle.
	w, ok, armed := s.SetTaskWaitingConfirm(task.ID, "被安全检查拦住，等确认继续处理仓库", false)
	if !ok || armed || w.Status != TaskWaiting || w.WaitingSince == nil {
		t.Fatalf("manual wait = %+v ok=%v armed=%v", w, ok, armed)
	}
	s.mu.Lock()
	s.tasks[task.ID].LastActivityAt = s.tasks[task.ID].LastActivityAt.Add(-2 * time.Hour)
	s.mu.Unlock()
	for _, snap := range s.tasksSnapshotLocked() {
		if snap.ID == task.ID && snap.Status != TaskWaiting {
			t.Fatalf("waiting task reclassified as %s", snap.Status)
		}
	}
	if _, msg := s.ValidateTask(task.ID, "tok"); msg == "" {
		t.Fatal("write during manual wait must be blocked with instructions")
	}
	// Approve releases and queues directive.
	a, ok := s.ApproveWaiting(task.ID)
	if !ok || a.Status != TaskRunning || len(a.Directives) != 1 {
		t.Fatalf("approve = %+v ok=%v", a, ok)
	}
	// Auto wait in authorized workspace arms countdown; sensitive never arms.
	_, _, armed = s.SetTaskWaitingConfirm(task.ID, "被安全检查拦住，等确认继续处理仓库", true)
	if !armed {
		t.Fatal("eligible wait should arm auto-continue")
	}
	_, _, armed = s.SetTaskWaitingConfirm(task.ID, "等确认删除旧文件", true)
	if armed {
		t.Fatal("sensitive wait must never auto-continue")
	}
	if !SensitiveWaitingReason("等确认公开仓库") || SensitiveWaitingReason("等确认继续改代码") {
		t.Fatal("sensitive classification wrong")
	}
}

// Auto-continue release is a stream event stamped with the
// countdown expiry (effective time), not a pinned banner and
// not stamped with whenever the sweep next ran. It must
// survive finish + restart exactly once, in place.
func TestAutoContinueReleaseIsStreamEventAtEffectiveTime(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	task := s.StartTask("tok", "项目", "MuseBridge-repo", []string{"第一步"}, "第一步", "做事")
	if _, _, armed := s.SetTaskWaitingConfirm(task.ID, "被安全检查拦住，等确认继续处理仓库", true); !armed {
		t.Fatal("eligible wait should arm auto-continue")
	}
	effective := time.Now().UTC().Add(-time.Minute)
	s.mu.Lock()
	s.tasks[task.ID].WaitingAutoAt = &effective
	s.mu.Unlock()
	// A later event recorded before the sweep runs: the note
	// must still carry the earlier effective time so the
	// frontend sorts it before this, not after.
	s.Record(Event{TokenID: "tok", TaskID: task.ID, Tool: "report", Category: "report", Target: "倒计时后继续干活", Status: "ok"})
	snap := s.Snapshot(0)
	var notes []Event
	for _, e := range snap.Events {
		if e.Category == "auto-continue" {
			notes = append(notes, e)
		}
	}
	if len(notes) != 1 {
		t.Fatalf("want exactly 1 auto-continue event, got %d: %+v", len(notes), snap.Events)
	}
	if !notes[0].At.Equal(effective) {
		t.Fatalf("event at = %v, want effective %v", notes[0].At, effective)
	}
	if notes[0].Target != "已自动继续（已授权项目自动继续）：被安全检查拦住，等确认继续处理仓库" || notes[0].Source != "system" {
		t.Fatalf("event = %+v", notes[0])
	}
	// Restart (history task reopened): still exactly one, same stamp.
	s2 := NewStore(dir)
	events, _ := s2.EventsPage(task.ID, 0, 0)
	count := 0
	for _, e := range events {
		if e.Category == "auto-continue" {
			count++
			if !e.At.Equal(effective) {
				t.Fatalf("after reload at = %v, want %v", e.At, effective)
			}
		}
	}
	if count != 1 {
		t.Fatalf("after reload want 1 auto-continue event, got %d", count)
	}
}

// Legacy tasks carry only the scalar AutoNote. On load it is
// backfilled into a stream event at waiting-directive time +
// countdown, once, so history shows it in place.
func TestLegacyAutoNoteBackfilledOnLoad(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	task := s.StartTask("tok", "项目", "MuseBridge-repo", []string{"第一步"}, "第一步", "做事")
	waitAt := time.Now().UTC().Add(-time.Hour)
	s.Record(Event{TokenID: "tok", TaskID: task.ID, Tool: "report", Category: "directive", Source: "system", At: waitAt, Target: "等待确认（将自动继续）：被安全检查拦住", Status: "ok"})
	s.mu.Lock()
	s.tasks[task.ID].AutoNote = "已自动继续（已授权项目自动继续）：被安全检查拦住"
	s.persistLocked()
	s.mu.Unlock()

	for i := 0; i < 2; i++ { // second load must not duplicate
		s2 := NewStore(dir)
		events, _ := s2.EventsPage(task.ID, 0, 0)
		count := 0
		for _, e := range events {
			if e.Category == "auto-continue" {
				count++
				if want := waitAt.Add(AutoContinueDelay); !e.At.Equal(want) {
					t.Fatalf("load %d: backfilled at = %v, want %v", i, e.At, want)
				}
			}
		}
		if count != 1 {
			t.Fatalf("load %d: want 1 backfilled event, got %d", i, count)
		}
	}
}
