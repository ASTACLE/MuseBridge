package gateway

import (
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/activity"
)

func TestReportGateRejectsLazy(t *testing.T) {
	task := &activity.Task{CurrentStep: 1, Plan: []activity.PlanStep{{Title: "阶段1汇报闸门", Status: "in_progress"}, {Title: "阶段2事件存储", Status: "pending"}}}
	good := "我正在把汇报闸门接进网关，因为电报体汇报让反馈流看不懂在干什么"
	cases := []struct {
		name string
		req  reportRequest
	}{
		{"empty actions tick", reportRequest{ReportVersion: 2, Narrative: good, DoneStep: 1, CurrentStep: 2}},
		{"telegraph narrative", reportRequest{ReportVersion: 2, Narrative: "阶段1 闸门 actions 校验", DoneStep: 1, Actions: []reportAction{{Verb: "已改", Object: "x.go"}}}},
		{"repeat title", reportRequest{ReportVersion: 2, Narrative: "阶段1汇报闸门正在做", DoneStep: 1, Actions: []reportAction{{Verb: "已改", Object: "x.go"}}}},
		{"finish no summary", reportRequest{ReportVersion: 2, Narrative: good, Finish: true, Actions: []reportAction{{Verb: "已部署", Object: "v1"}}}},
		{"action no object", reportRequest{ReportVersion: 2, Narrative: good, DoneStep: 1, Actions: []reportAction{{Verb: "已修改"}}}},
		{"legacy tick", reportRequest{Doing: "做第二步", DoneStep: 1, CurrentStep: 2}},
	}
	for _, c := range cases {
		if msg, _ := validateReportV2(&c.req, task); msg == "" {
			t.Fatalf("%s: want rejection", c.name)
		}
	}
	// Good v2 tick passes; legacy start passes with upgrade hint.
	ok := reportRequest{ReportVersion: 2, Narrative: good, DoneStep: 1, CurrentStep: 2, Actions: []reportAction{{Verb: "已修改", Object: "report_validate.go", Result: "新增校验"}}}
	if msg, _ := validateReportV2(&ok, task); msg != "" {
		t.Fatalf("good v2 tick rejected: %s", msg)
	}
	legacy := reportRequest{Project: "旧项目", Plan: []string{"第一步"}, Doing: "正在做第一步"}
	msg, hint := validateReportV2(&legacy, nil)
	if msg != "" || hint == "" {
		t.Fatalf("legacy start: msg=%q hint=%q", msg, hint)
	}
	files := []string{"a.go"}
	fin := reportRequest{ReportVersion: 2, Narrative: good, Finish: true,
		Actions: []reportAction{{Verb: "已部署", Object: "v1"}},
		Summary: &activity.FinishSummary{Conclusion: "闸门已上线并验证通过", Evidence: []string{"go test 全过"}, Files: &files}}
	if msg, _ := validateReportV2(&fin, task); msg != "" {
		t.Fatalf("good finish rejected: %s", msg)
	}
}

func TestNoTaskGuessing(t *testing.T) {
	s := activity.NewStore(t.TempDir())
	task := s.StartTask("tok", "项目甲", "w", []string{"第一步"}, "正在做", "为什么")
	s.Record(activity.Event{TokenID: "tok", Tool: "read", Target: "a.txt", Status: "ok"})
	snap := s.Snapshot(10)
	for _, e := range snap.Events {
		if e.TaskID == task.ID {
			t.Fatalf("event without task_id was guessed into %s", task.ID)
		}
	}
}
