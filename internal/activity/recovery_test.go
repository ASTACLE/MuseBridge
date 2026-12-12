package activity

import (
	"testing"
	"time"
)

func TestClaimRecoveryLeaseAndLimits(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok", "会停滞的任务", "w", []string{"第一步", "第二步"}, "正在做", "验证")
	// Fresh heartbeat: not claimable at the real threshold.
	if c := s.ClaimRecovery(task.ID, "tok", StalledAfter); c.Claimed {
		t.Fatal("fresh task claimed")
	}
	// Stalled: claimable once, lease blocks the second claim.
	c := s.ClaimRecovery(task.ID, "tok", 0)
	if !c.Claimed || c.Task == nil || c.Recoveries != 1 {
		t.Fatalf("first claim: %+v", c)
	}
	if c2 := s.ClaimRecovery(task.ID, "tok", 0); c2.Claimed {
		t.Fatal("double recovery under lease")
	}
	// Expire lease, claim again (2nd), expire, third escalates.
	for i := 0; i < 2; i++ {
		s.mu.Lock()
		past := time.Now().UTC().Add(-time.Minute)
		s.tasks[task.ID].RecoveryLeaseUntil = &past
		s.tasks[task.ID].LastActivityAt = past
		s.mu.Unlock()
		c = s.ClaimRecovery(task.ID, "tok", 0)
		if i == 0 && !c.Claimed {
			t.Fatalf("second claim: %+v", c)
		}
		if i == 1 && (c.Claimed || !c.Escalate) {
			t.Fatalf("third claim must escalate, not claim: %+v", c)
		}
	}
}

func TestWaitingTaskNeverRecovered(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok", "等确认的任务", "w", []string{"第一步"}, "正在做", "验证")
	s.SetTaskWaitingConfirm(task.ID, "被安全检查拦住，等你确认", false)
	if c := s.ClaimRecovery(task.ID, "tok", 0); c.Claimed || c.Escalate {
		t.Fatalf("waiting task recovered: %+v", c)
	}
	if got := s.StalledTasks("tok", 0); len(got) != 0 {
		t.Fatalf("waiting task listed as stalled: %+v", got)
	}
}
