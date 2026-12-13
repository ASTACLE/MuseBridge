package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// MuseMesh node registry: status post requires auth, local list merges
// accounts with reported node state, stale nodes go offline.
func TestNodeRegistry(t *testing.T) {
	s, tokID, plain := gateServer(t)
	handler := s.requireAuth(s.nodeStatusHandler)

	// Unauthenticated post refused.
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, "/api/v1/node/status",
		strings.NewReader(`{"version":"dev"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth node status: want 401 got %d", rec.Code)
	}

	body := `{"version":"0.1.0","virtual_ip":"10.0.0.21/24","network_up":true,"watch_dir":"/tmp/proj","task_id":"t-1","changes":3}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/node/status", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+plain)
	rec = httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("node status: want 200 got %d %s", rec.Code, rec.Body.String())
	}

	listNodes := func() []map[string]any {
		rec := httptest.NewRecorder()
		s.localNodesHandler(rec, httptest.NewRequest(http.MethodGet, "/local/v1/nodes", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("local nodes: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Nodes []map[string]any `json:"nodes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Nodes
	}
	nodes := listNodes()
	if len(nodes) != 1 {
		t.Fatalf("want 1 node, got %v", nodes)
	}
	n := nodes[0]
	if n["token_id"] != tokID || n["online"] != true || n["virtual_ip"] != "10.0.0.21/24" ||
		n["network_up"] != true || n["changes"] != float64(3) {
		t.Fatalf("merged node wrong: %v", n)
	}

	// Stale: last seen beyond threshold -> offline, data retained.
	s.nodes.mu.Lock()
	s.nodes.nodes[tokID].LastSeen = time.Now().Add(-nodeStaleAfter - time.Second)
	s.nodes.mu.Unlock()
	n = listNodes()[0]
	if n["online"] != false || n["virtual_ip"] != "10.0.0.21/24" {
		t.Fatalf("stale node should be offline with data kept: %v", n)
	}
}
