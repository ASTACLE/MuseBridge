package gateway

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/musemesh"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// End-to-end: two real node daemons against the real gateway routes.
// A sends B a file and a task, the user approves an exec job, and the
// local console lists B's share folder. No mocks in the chain.
func TestMeshEndToEnd(t *testing.T) {
	s, aID, aPlain, bID, bPlain := meshServer(t)
	all := token.MeshPerms{FileTransfer: true, RemoteFolder: true, FolderWrite: true, FolderDelete: true, CrossExec: true}
	if err := s.tokens.SetMesh(aID, all); err != nil {
		t.Fatal(err)
	}
	if err := s.tokens.SetMesh(bID, all); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	hub := httptest.NewServer(mux)
	defer hub.Close()

	startNode := func(name, plain, listen string) (share string, cancel context.CancelFunc) {
		home := t.TempDir()
		share = t.TempDir()
		cfg := musemesh.DefaultConfig()
		cfg.NodeName = name
		cfg.MBURL = hub.URL
		cfg.Listen = listen
		cfg.ShareDir = share
		cfg.HeartbeatSec = 5
		d, err := musemesh.NewDaemon(home, cfg, log.New(io.Discard, "", 0))
		if err != nil {
			t.Fatal(err)
		}
		if err := d.SaveIdentity(musemesh.Identity{AccessKey: plain}); err != nil {
			t.Fatal(err)
		}
		ctx, cancelFn := context.WithCancel(context.Background())
		go func() { _ = d.Run(ctx) }()
		// Wait for local API.
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			resp, err := http.Get("http://" + listen + "/status")
			if err == nil && resp.StatusCode == http.StatusOK {
				_ = resp.Body.Close()
				return share, cancelFn
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("node %s local API never came up", name)
		return share, cancelFn
	}
	shareA, cancelA := startNode("A", aPlain, "127.0.0.1:18091")
	defer cancelA()
	shareB, cancelB := startNode("B", bPlain, "127.0.0.1:18092")
	defer cancelB()

	post := func(url, body string) map[string]any {
		t.Helper()
		resp, err := http.Post(url, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(data, &out)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %s: %d %s", url, resp.StatusCode, data)
		}
		return out
	}
	waitJob := func(id string) map[string]any {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			resp, err := http.Get("http://127.0.0.1:18091/job?id=" + id)
			if err == nil {
				data, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				var out struct {
					Job map[string]any `json:"job"`
				}
				_ = json.Unmarshal(data, &out)
				if st, _ := out.Job["status"].(string); st == "done" || st == "failed" || st == "rejected" {
					return out.Job
				}
			}
			time.Sleep(300 * time.Millisecond)
		}
		t.Fatalf("job %s never finished", id)
		return nil
	}

	// File A -> B.
	src := filepath.Join(shareA, "note.txt")
	if err := os.WriteFile(src, []byte("from A with love"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := post("http://127.0.0.1:18091/send-file", `{"to":"`+bID+`","path":`+jsonStr(src)+`}`)
	job := waitJob(out["job_id"].(string))
	if job["status"] != "done" {
		t.Fatalf("file job: %v", job)
	}
	got, err := os.ReadFile(filepath.Join(shareB, "inbox", "note.txt"))
	if err != nil || string(got) != "from A with love" {
		t.Fatalf("received file: %v %q", err, got)
	}

	// Task A -> B inbox.
	out = post("http://127.0.0.1:18091/task", `{"to":"`+bID+`","title":"check the thing","body":"details here"}`)
	jobID := out["job"].(map[string]any)["id"].(string)
	if job := waitJob(jobID); job["status"] != "done" {
		t.Fatalf("task job: %v", job)
	}
	resp, err := http.Get("http://127.0.0.1:18092/inbox")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(data), "check the thing") {
		t.Fatalf("B inbox: %s", data)
	}

	// Exec A -> B needs user approval first.
	out = post("http://127.0.0.1:18091/exec-request", `{"to":"`+bID+`","command":"echo e2e-exec-ok"}`)
	jobID = out["job"].(map[string]any)["id"].(string)
	if st := out["job"].(map[string]any)["status"]; st != "pending_approval" {
		t.Fatalf("exec should wait approval, got %v", st)
	}
	post(hub.URL+"/local/v1/mesh/jobs/"+jobID+"/approve", `{}`)
	if job := waitJob(jobID); job["status"] != "done" || !strings.Contains(job["result"].(string), "e2e-exec-ok") {
		t.Fatalf("exec job: %v", job)
	}

	// Folder list of B from the local console.
	out = post(hub.URL+"/local/v1/mesh/jobs", `{"to":"`+bID+`","kind":"folder_list","path":"inbox"}`)
	jobID = out["job"].(map[string]any)["id"].(string)
	deadline := time.Now().Add(30 * time.Second)
	for {
		j, ok := s.meshGet(jobID)
		if ok && (j.Status == meshDone || j.Status == meshFailed) {
			if j.Status != meshDone || !strings.Contains(j.Result, "note.txt") {
				t.Fatalf("folder list job: %+v", j)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("folder list job never finished")
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func jsonStr(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}
