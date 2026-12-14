package activity

import (
	"testing"
	"time"
)

func TestEffectivePathsFiltersChurn(t *testing.T) {
	got := EffectivePaths([]string{"internal/a.go", "tmp/x.txt", "app.log", "node_modules/y.js", "web/src/App.tsx", ".git/index"})
	if len(got) != 2 {
		t.Fatalf("effective=%v want 2 real files", got)
	}
}

func TestHeartbeatSignalsZeroMovesNothingComputeMovesComputeOnly(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "项目", "ws", []string{"第一步做完它"}, "正在做第一步", "为了验证")
	// Backdate clocks.
	s.mu.Lock()
	old := time.Now().Add(-10 * time.Minute)
	s.tasks[task.ID].LastActivityAt = old
	s.tasks[task.ID].LastReportAt = old
	s.mu.Unlock()

	if _, _, eff, _ := s.HeartbeatSignals(task.ID, "alive", "节点在线", Signals{}); eff != 0 {
		t.Fatalf("zero batch eff=%d", eff)
	}
	got, _ := s.TaskByID(task.ID)
	if got.LastComputeAt != nil || got.LastHeartbeatAt != nil {
		t.Fatal("all-zero heartbeat must not fake life")
	}
	// Compute-only: moves compute clock, dual-clock says not stalled.
	s.HeartbeatSignals(task.ID, "local-work", "子进程在跑测试", Signals{ChildCPUMs: 5000, ChildIOBytes: 1024})
	got, _ = s.TaskByID(task.ID)
	if got.LastComputeAt == nil {
		t.Fatal("compute delta must stamp compute clock")
	}
	if dualClockStale(&got, time.Now(), StallFeedbackAfter) {
		t.Fatal("fresh compute clock must not judge stall")
	}
	// Churn-only paths: no effective diff, no progress.
	_, _, eff, _ := s.HeartbeatSignals(task.ID, "local-work", "刷临时文件", Signals{ChangedPaths: []string{"tmp/a.txt", "x.log"}})
	if eff != 0 {
		t.Fatalf("churn paths eff=%d want 0", eff)
	}
	// Real diff moves progress.
	_, _, eff, _ = s.HeartbeatSignals(task.ID, "local-work", "改了代码", Signals{ChangedPaths: []string{"internal/a.go"}, DiffLines: 30})
	if eff != 1 {
		t.Fatalf("real diff eff=%d", eff)
	}
	got, _ = s.TaskByID(task.ID)
	if got.LastProgressAt == nil || got.ChurnLines != 30 {
		t.Fatalf("progress/churn not recorded: %+v", got)
	}
}

func TestScopeDeviationAndChurnWarning(t *testing.T) {
	task := Task{CurrentStep: 1, Plan: []PlanStep{{Title: "改网关", Status: StepInProgress, Scope: []string{"internal/gateway"}}}}
	if ScopeDeviation(task, "internal/gateway/handlers.go") != "" {
		t.Fatal("in-scope target flagged")
	}
	if ScopeDeviation(task, "web/src/App.tsx") == "" {
		t.Fatal("out-of-scope target not flagged")
	}
	noScope := Task{CurrentStep: 1, Plan: []PlanStep{{Title: "x"}}}
	if ScopeDeviation(noScope, "anywhere.go") != "" {
		t.Fatal("no declared scope must not invent judgement")
	}
	if ChurnWarning(Task{ChurnFiles: 41}) == "" || ChurnWarning(Task{ChurnFiles: 3}) != "" {
		t.Fatal("churn warning thresholds wrong")
	}
}
