package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/checkpoint"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/exec"
	"github.com/ASTACLE/MuseBridge/internal/files"
	"github.com/ASTACLE/MuseBridge/internal/mcp"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// Full HTTP smoke: report a plan -> get task_id -> write without
// it is refused -> write with it passes the gate (and then fails
// downstream on this Linux box, where the Windows root does not
// exist; what matters is it is no longer the task gate refusing).
func TestTaskFlowSmoke(t *testing.T) {
	dir := t.TempDir()
	tokens := token.NewStore(filepath.Join(dir, "tokens.json"))
	_, plain, err := tokens.Create("smoke", token.Scopes{Read: true, Write: true, Exec: true}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	roots := files.DefaultRoots()
	srv := NewServer(
		config.Config{Addr: "127.0.0.1:0", DataDir: dir},
		mcp.NewClient("http://127.0.0.1:1/mcp"), roots, files.NewGuard(roots, ""),
		tokens, activity.NewStore(dir), exec.NewJobStore(), nil,
		exec.NewRunner("", nil, nil),
	)
	srv.cps = map[string]checkpoint.Info{}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	post := func(path, body string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	code, out := post("/api/v1/report", `{"project":"smoke","workspace":"","plan":["第一步","第二步"],"doing":"做第一步","purpose":"冒烟测试"}`)
	if code != http.StatusOK {
		t.Fatalf("report plan: %d %v", code, out)
	}
	taskID, _ := out["task_id"].(string)
	if taskID == "" {
		t.Fatalf("no task_id issued: %v", out)
	}
	code, out = post("/api/v1/write", `{"root":"muse","path":"a.txt","content":"x"}`)
	if code != http.StatusForbidden || !strings.Contains(out["error"].(string), "task_id") {
		t.Fatalf("write without task_id should be gate-refused: %d %v", code, out)
	}
	code, out = post("/api/v1/write", `{"root":"muse","path":"a.txt","content":"x","task_id":"`+taskID+`"}`)
	if code == http.StatusForbidden && strings.Contains(out["error"].(string), "task_id") {
		t.Fatalf("write with task_id still gate-refused: %d %v", code, out)
	}
	// Tick step 1, move to step 2, finish.
	code, out = post("/api/v1/report", `{"report_version":2,"task_id":"`+taskID+`","narrative":"我已经把第一步做完了，现在开始做第二步来验证打钩","actions":[{"verb":"已验证","object":"第一步","result":"通过"}],"done_step":1,"current_step":2}`)
	if code != http.StatusOK {
		t.Fatalf("step update: %d %v", code, out)
	}
	task := out["task"].(map[string]any)
	plan := task["plan"].([]any)
	if plan[0].(map[string]any)["status"] != "done" || plan[1].(map[string]any)["status"] != "in_progress" {
		t.Fatalf("plan ticks wrong: %v", plan)
	}
	// Local activity snapshot carries the task card data.
	resp, err := http.Get(ts.URL + "/local/v1/activity")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var snap map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&snap)
	tasks, _ := snap["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("snapshot tasks: %v", snap["tasks"])
	}
}
