package gateway

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ASTACLE/MuseBridge/internal/token"
)

// MuseMesh node registry (step 2/3 foundation): each MuseMesh node
// tool periodically posts its status here; the node console page
// (step 4) reads the merged view from /local/v1/nodes. State is
// in-memory on purpose: a node that stops reporting goes stale and is
// shown offline, never resurrected from disk as fake-online. Identity
// is the account token — one node, one account, no impersonation.

type nodeStatus struct {
	TokenID    string    `json:"token_id"`
	Name       string    `json:"name"`
	Version    string    `json:"version,omitempty"`
	VirtualIP  string    `json:"virtual_ip,omitempty"`
	NetworkUp  bool      `json:"network_up"`
	WatchDir   string    `json:"watch_dir,omitempty"`
	TaskID     string    `json:"task_id,omitempty"`
	LastChange time.Time `json:"last_change,omitempty"`
	Changes    int       `json:"changes"`
	LastSeen   time.Time `json:"last_seen"`
	Online     bool      `json:"online"`
}

type nodeStore struct {
	mu    sync.Mutex
	nodes map[string]*nodeStatus
}

func newNodeStore() *nodeStore { return &nodeStore{nodes: map[string]*nodeStatus{}} }

// nodeStaleAfter: three missed 60s heartbeats = offline.
const nodeStaleAfter = 3 * time.Minute

// ensureNodes lazily initializes the registry so a Server built
// outside NewServer (tests, embeddings) cannot nil-panic here.
func (s *Server) ensureNodes() {
	s.nodesOnce.Do(func() {
		if s.nodes == nil {
			s.nodes = newNodeStore()
		}
	})
}

func (s *Server) nodeStatusHandler(w http.ResponseWriter, r *http.Request, tok *token.Token) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		// Name is the node tool's own name (e.g. node-b), which may
		// differ from the MB account name. It is what peers address
		// this node by (resolveMeshTarget, mesh peers node_name), so
		// it must come from the node's report — hard-coding the
		// account name here made node-name addressing dead code.
		Name       string    `json:"name"`
		Version    string    `json:"version"`
		VirtualIP  string    `json:"virtual_ip"`
		NetworkUp  bool      `json:"network_up"`
		WatchDir   string    `json:"watch_dir"`
		TaskID     string    `json:"task_id"`
		LastChange time.Time `json:"last_change"`
		Changes    int       `json:"changes"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if req.Changes < 0 || utf8.RuneCountInString(name) > 64 ||
		len(req.Version) > 64 || len(req.VirtualIP) > 64 ||
		len(req.WatchDir) > 512 || len(req.TaskID) > 128 {
		writeAPIError(w, http.StatusBadRequest, "node status fields out of range")
		return
	}
	if name == "" {
		// Older node tools report no name: fall back to the account
		// name so the registry entry is never nameless.
		name = tok.Name
	}
	s.ensureNodes()
	s.nodes.mu.Lock()
	s.nodes.nodes[tok.ID] = &nodeStatus{
		TokenID: tok.ID, Name: name, Version: req.Version,
		VirtualIP: req.VirtualIP, NetworkUp: req.NetworkUp,
		WatchDir: req.WatchDir, TaskID: req.TaskID,
		LastChange: req.LastChange, Changes: req.Changes,
		LastSeen: time.Now(),
	}
	s.nodes.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// localNodesHandler serves the node console: every account, merged
// with its MuseMesh node status when one has reported. Accounts
// without a node tool appear with online=false and no node fields —
// honest absence, not fake data.
func (s *Server) localNodesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	now := time.Now()
	s.ensureNodes()
	s.nodes.mu.Lock()
	reported := make(map[string]nodeStatus, len(s.nodes.nodes))
	for id, n := range s.nodes.nodes {
		cp := *n
		cp.Online = now.Sub(cp.LastSeen) <= nodeStaleAfter
		reported[id] = cp
	}
	s.nodes.mu.Unlock()

	tokens, err := s.tokens.List()
	if err != nil {
		writeError(w, err)
		return
	}
	out := []map[string]any{}
	for _, tok := range tokens {
		entry := map[string]any{
			"token_id": tok.ID, "name": tok.Name, "device": tok.Device,
			"network_enabled": tok.NetworkEnabled, "online": false, "mesh": tok.Mesh,
		}
		if n, ok := reported[tok.ID]; ok {
			entry["node_name"] = n.Name
			entry["online"] = n.Online
			entry["version"] = n.Version
			entry["virtual_ip"] = n.VirtualIP
			entry["network_up"] = n.NetworkUp
			entry["watch_dir"] = n.WatchDir
			entry["task_id"] = n.TaskID
			entry["last_change"] = n.LastChange
			entry["changes"] = n.Changes
			entry["last_seen"] = n.LastSeen
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["name"].(string) < out[j]["name"].(string)
	})
	writeJSON(w, http.StatusOK, map[string]any{"nodes": out})
}
