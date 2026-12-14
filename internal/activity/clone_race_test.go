package activity

import (
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// Task shallow-copy race regression (second review): tasks
// leaving the store shared Plan/FollowUps/Directives slices,
// the checkpoint pointer and time pointers with the stored
// task, so a handler marshaling a snapshot raced report
// handling mutating plan steps in place — and a caller could
// rewrite stored state through the copy.
func TestTaskSnapshotIsolation(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "proj", "ws", []string{"设计", "实现"}, "设计中", "定方案")
	// Enrich the stored task with every reference field.
	s.mu.Lock()
	stored := s.tasks[task.ID]
	stored.Plan[0].Scope = []string{"a/"}
	stored.FollowUps = []string{"跟进一"}
	stored.Directives = []Directive{{Text: "纠偏", At: time.Now().UTC()}}
	stored.Checkpoint = &CheckpointInfo{Kind: "commit", Ref: "abc", Untracked: []string{"x.txt"}}
	fin := time.Now().UTC()
	stored.FinishedAt = &fin
	s.mu.Unlock()

	snap, ok := s.TaskByID(task.ID)
	if !ok {
		t.Fatal("task missing")
	}
	snap.Plan[0].Status = StepDone
	snap.Plan[0].Scope[0] = "mutated/"
	snap.FollowUps[0] = "mutated"
	snap.Directives[0].Text = "mutated"
	snap.Checkpoint.Ref = "mutated"
	snap.Checkpoint.Untracked[0] = "mutated"
	*snap.FinishedAt = time.Time{}

	again, _ := s.TaskByID(task.ID)
	if again.Plan[0].Status == StepDone || again.Plan[0].Scope[0] != "a/" ||
		again.FollowUps[0] != "跟进一" || again.Directives[0].Text != "纠偏" ||
		again.Checkpoint.Ref != "abc" || again.Checkpoint.Untracked[0] != "x.txt" ||
		again.FinishedAt.IsZero() {
		t.Fatalf("snapshot mutation leaked into stored task: %+v", again)
	}
}

// Concurrent snapshot marshaling vs plan mutation: run with
// -race. Before cloneTask this raced on Plan[i].Status.
func TestTaskConcurrentSnapshotAndUpdate(t *testing.T) {
	s := NewStore(t.TempDir())
	task := s.StartTask("tok1", "proj", "ws", []string{"一", "二", "三"}, "做", "为什么")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_, _ = json.Marshal(s.Snapshot(10))
				if t2, ok := s.TaskByID(task.ID); ok {
					_, _ = json.Marshal(t2)
				}
			}
		}()
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				s.UpdateTask(task.ID, nil, 1+(j%3), 0, "推进中", "", false)
				s.AddDirective(task.ID, "纠偏")
				s.TakeDirectives(task.ID)
			}
		}(i)
	}
	wg.Wait()
}

// Record must clone its input: the caller keeps the Summary
// pointer and may mutate it after Record returns; the stored
// event (marshaled later by snapshots) must not follow.
func TestRecordClonesInputSummary(t *testing.T) {
	s := NewStore(t.TempDir())
	files := []string{"a.go"}
	sum := &FinishSummary{Conclusion: "完成", Evidence: []string{"测试过"}, Files: &files}
	s.Record(Event{TokenID: "tok1", Tool: "report", Status: "ok", Summary: sum})
	sum.Conclusion = "改了"
	sum.Evidence[0] = "改了"
	files[0] = "b.go"

	snap := s.Snapshot(10)
	if len(snap.Events) != 1 || snap.Events[0].Summary == nil {
		t.Fatalf("events wrong: %+v", snap.Events)
	}
	got := snap.Events[0].Summary
	if got.Conclusion != "完成" || got.Evidence[0] != "测试过" || (*got.Files)[0] != "a.go" {
		t.Fatalf("stored event mutated through Record input: %+v files=%v", got, *got.Files)
	}
}
