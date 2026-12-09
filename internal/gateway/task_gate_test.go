package gateway

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

func gateServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	tokens := token.NewStore(filepath.Join(dir, "tokens.json"))
	tok, plain, err := tokens.Create("test", token.Scopes{Read: true, Write: true, Exec: true, Search: true}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{tokens: tokens, act: activity.NewStore(dir)}
	srv.act.SetReport(activity.Report{TokenID: tok.ID, Project: "p", Doing: "d"})
	return srv, tok.ID, plain
}

func callGate(s *Server, tool, plain, body string) int {
	handler := s.requireOp(token.OpWrite, tool, func(w http.ResponseWriter, r *http.Request, tok *token.Token) {
		writeJSON(w, http.StatusOK, map[string]any{"task_id": taskIDFrom(r)})
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/"+tool, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+plain)
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec.Code
}

func TestWriteWithoutTaskIDRejected(t *testing.T) {
	s, _, plain := gateServer(t)
	if code := callGate(s, "write", plain, `{"path":"a.txt","content":"x"}`); code != http.StatusForbidden {
		t.Fatalf("write without task_id: want 403, got %d", code)
	}
}

func TestWriteWithTaskIDAllowed(t *testing.T) {
	s, tokID, plain := gateServer(t)
	task := s.act.StartTask(tokID, "p", "w", []string{"step"}, "doing", "why")
	body := `{"path":"a.txt","content":"x","task_id":"` + task.ID + `"}`
	if code := callGate(s, "write", plain, body); code != http.StatusOK {
		t.Fatalf("write with task_id: want 200, got %d", code)
	}
}

func TestReadWithoutTaskIDAllowed(t *testing.T) {
	s, _, plain := gateServer(t)
	handler := s.requireOp(token.OpRead, "read", func(w http.ResponseWriter, r *http.Request, tok *token.Token) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/read?root=muse&path=a.txt", nil)
	req.Header.Set("Authorization", "Bearer "+plain)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("read without task_id: want 200, got %d", rec.Code)
	}
}

func TestHeavyCommandDetection(t *testing.T) {
	if !isHeavyCommand(execRequest{Command: "go build ./..."}) {
		t.Fatal("go build must queue")
	}
	if isHeavyCommand(execRequest{Command: "git status"}) {
		t.Fatal("git status must not queue")
	}
}
