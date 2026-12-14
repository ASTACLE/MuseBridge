package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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

// Registry persistence: entries survive a restart (shown offline
// until a fresh heartbeat), corrupt files are quarantined, and
// ancient entries are pruned.
func TestNodeRegistryPersists(t *testing.T) {
	dir := t.TempDir()
	ns := newNodeStore()
	ns.dir = dir
	ns.nodes["tok_a"] = &nodeStatus{TokenID: "tok_a", Name: "node-a",
		VirtualIP: "10.0.0.21/24", LastSeen: time.Now().Add(-time.Hour)}
	ns.nodes["tok_old"] = &nodeStatus{TokenID: "tok_old", Name: "gone",
		LastSeen: time.Now().Add(-31 * 24 * time.Hour)}
	ns.mu.Lock()
	ns.saveLocked()
	ns.mu.Unlock()

	ns2 := newNodeStore()
	ns2.dir = dir
	ns2.mu.Lock()
	ns2.loadLocked()
	ns2.mu.Unlock()
	got, ok := ns2.nodes["tok_a"]
	if !ok || got.VirtualIP != "10.0.0.21/24" || got.Online {
		t.Fatalf("restored registry wrong: %+v ok=%v", got, ok)
	}
	if _, ok := ns2.nodes["tok_old"]; ok {
		t.Fatal("ancient entry not pruned")
	}
	// Corrupt file: quarantined, empty registry, no crash.
	if err := os.WriteFile(dir+"/mesh-nodes.json", []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	ns3 := newNodeStore()
	ns3.dir = dir
	ns3.mu.Lock()
	ns3.loadLocked()
	ns3.mu.Unlock()
	if len(ns3.nodes) != 0 {
		t.Fatal("corrupt registry should start empty")
	}
}
