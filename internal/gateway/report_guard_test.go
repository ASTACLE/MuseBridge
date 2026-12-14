package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/elevated"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// Guard: a report naming another token's task (or an unknown id)
// must be refused before anything mutates — no task update, no
// waiting mark, and no SetReport (which would refresh the
// caller's report TTL on a refused call).
func TestReportForeignTaskRefusedBeforeMutation(t *testing.T) {
	dir := t.TempDir()
	act := activity.NewStore(dir)
	task := act.StartTask("tokA", "项目甲", dir, []string{"第一步", "第二步"}, "做第一步", "测试归属")
	s := &Server{act: act}
	foreign := &token.Token{ID: "tokB"}

	report := func(tok *token.Token, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/report", strings.NewReader(body))
		rec := httptest.NewRecorder()
		s.reportHandler(rec, req, tok)
		return rec.Code
	}

	// Foreign progress update.
	if code := report(foreign, `{"task_id":"`+task.ID+`","doing":"篡改进度","purpose":"越权改别人的任务","done_step":1}`); code != http.StatusBadRequest {
		t.Fatalf("foreign update: got %d, want 400", code)
	}
	// Foreign waiting mark.
	if code := report(foreign, `{"task_id":"`+task.ID+`","doing":"假装等待","purpose":"越权标记等待","waiting":true,"waiting_reason":"假的"}`); code != http.StatusBadRequest {
		t.Fatalf("foreign waiting: got %d, want 400", code)
	}
	// Unknown task id.
	if code := report(foreign, `{"task_id":"t-9999","doing":"乱报","purpose":"不存在的任务"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown task: got %d, want 400", code)
	}

	got, ok := act.TaskByID(task.ID)
	if !ok {
		t.Fatal("task vanished")
	}
	if got.Doing != "做第一步" || got.Status != activity.TaskRunning || got.WaitingReason != "" {
		t.Fatalf("foreign report mutated the task: %+v", got)
	}
	if got.Plan[0].Status == activity.StepDone {
		t.Fatalf("foreign report ticked a step: %+v", got.Plan)
	}
	for _, rep := range act.Snapshot(0).Reports {
		if rep.TokenID == "tokB" {
			t.Fatalf("refused report still recorded SetReport: %+v", rep)
		}
	}

	// Control: the owner can still update.
	if code := report(&token.Token{ID: "tokA"}, `{"task_id":"`+task.ID+`","doing":"继续第一步","purpose":"正常汇报"}`); code != http.StatusOK {
		t.Fatalf("owner update: got %d, want 200", code)
	}
}

// Guard: deciding a privileged (elevated) request is POST-only;
// a GET must not approve or reject anything.
func TestElevatedDecidePostOnly(t *testing.T) {
	dir := t.TempDir()
	aud, err := audit.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer aud.Close() // Windows cannot remove the temp dir while audit.log is open
	s := &Server{elev: elevated.NewStore(), audit: aud}
	created, err := s.elev.Create(elevated.Request{Action: "service-start", Name: "Spooler", Purpose: "测试"})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"approve", "reject"} {
		req := httptest.NewRequest(http.MethodGet, "/local/v1/elevated/"+created.ID+"/"+action, nil)
		req.SetPathValue("id", created.ID)
		rec := httptest.NewRecorder()
		s.localElevatedDecideHandler(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: got %d, want 405", action, rec.Code)
		}
	}
	if got := s.elev.List(); len(got) != 1 || got[0].Status != "pending" {
		t.Fatalf("GET decide mutated the request: %+v", got)
	}
	// Control: POST reject works.
	req := httptest.NewRequest(http.MethodPost, "/local/v1/elevated/"+created.ID+"/reject", nil)
	req.SetPathValue("id", created.ID)
	rec := httptest.NewRecorder()
	s.localElevatedDecideHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reject: got %d, want 200", rec.Code)
	}
}

// Follow-up instruction in the same task bubbles into the stream
// and a revised plan grows steps keeping done ticks (2026-12-14).
func TestReportFollowUpBubblesAndPlanGrows(t *testing.T) {
	dir := t.TempDir()
	act := activity.NewStore(dir)
	task := act.StartTask("tokA", "项目甲", dir, []string{"第一步", "第二步", "第三步"}, "做第一步", "测试后续")
	act.SetTaskInstruction(task.ID, "原指令做三步")
	act.UpdateTask(task.ID, nil, 2, 1, "做第二步", "推进", false)
	s := &Server{act: act}
	tok := &token.Token{ID: "tokA"}
	body := `{"task_id":"` + task.ID + `","doing":"加两步继续","purpose":"用户后续加内容","instruction":"再加两步内容","plan":["第一步","第二步","第三步","第四步","第五步"],"current_step":2,"report_version":2,"narrative":"用户加了内容，我把计划扩到五步继续推进。","actions":[{"verb":"扩","object":"计划","result":"三步变五步"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/report", strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.reportHandler(rec, req, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("follow-up report: got %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "follow_up_bubbled") {
		t.Fatalf("follow-up not bubbled: %s", rec.Body.String())
	}
	got, _ := act.TaskByID(task.ID)
	if len(got.Plan) != 5 {
		t.Fatalf("plan should grow to 5, got %d", len(got.Plan))
	}
	if got.Plan[0].Status != activity.StepDone {
		t.Fatalf("done tick lost: %+v", got.Plan[0])
	}
	found := false
	for _, e := range act.Snapshot(0).Events {
		if e.Category == "directive" && e.Source == "user" && e.Target == "再加两步内容" {
			found = true
		}
	}
	if !found {
		t.Fatal("follow-up bubble event missing")
	}
	// Repeat does not re-bubble.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/report", strings.NewReader(body))
	rec2 := httptest.NewRecorder()
	s.reportHandler(rec2, req2, tok)
	if strings.Contains(rec2.Body.String(), "follow_up_bubbled") {
		t.Fatal("repeat follow-up re-bubbled")
	}
}
