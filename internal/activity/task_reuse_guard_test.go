package activity

import "testing"

// Guard: re-reporting the same project name reuses the task, but
// must not auto-resume a task the user paused or one waiting for
// confirmation — only the user releases those states.
func TestStartTaskReuseKeepsPausedAndWaiting(t *testing.T) {
	s := NewStore(t.TempDir())

	paused := s.StartTask("tok1", "暂停项目", "ws", []string{"第一步"}, "做第一步", "测试")
	if _, ok := s.SetTaskControl(paused.ID, "pause"); !ok {
		t.Fatal("pause failed")
	}
	reused := s.StartTask("tok1", "暂停项目", "ws", []string{"第一步"}, "重报计划", "卡住后重报")
	if !reused.Reused || reused.ID != paused.ID {
		t.Fatalf("expected reuse of %s, got %+v", paused.ID, reused)
	}
	if reused.Status != TaskPaused {
		t.Fatalf("reuse auto-resumed a paused task: status=%s", reused.Status)
	}
	if got, _ := s.TaskByID(paused.ID); got.Status != TaskPaused || got.PausedAt == nil {
		t.Fatalf("stored task lost pause state: %+v", got)
	}

	waiting := s.StartTask("tok1", "等待项目", "ws", []string{"第一步"}, "做第一步", "测试")
	if _, ok, _ := s.SetTaskWaitingConfirm(waiting.ID, "等你确认", false); !ok {
		t.Fatal("waiting mark failed")
	}
	reused = s.StartTask("tok1", "等待项目", "ws", []string{"第一步"}, "重报计划", "卡住后重报")
	if reused.Status != TaskWaiting || reused.WaitingReason != "等你确认" || reused.WaitingSince == nil {
		t.Fatalf("reuse cleared waiting state: %+v", reused)
	}

	// Control: a running task still reuses as running.
	running := s.StartTask("tok1", "运行项目", "ws", []string{"第一步"}, "做第一步", "测试")
	reused = s.StartTask("tok1", "运行项目", "ws", []string{"第一步"}, "继续", "正常重报")
	if reused.ID != running.ID || reused.Status != TaskRunning {
		t.Fatalf("running reuse broken: %+v", reused)
	}
}
