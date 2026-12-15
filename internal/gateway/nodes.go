package gateway

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// MuseMesh node registry: each MuseMesh node tool periodically
// posts its status here; the node console page reads the merged
// view from /local/v1/nodes. The registry is persisted
// (<DataDir>/mesh-nodes.json, atomic 0600) so a MuseBridge
// restart does not blank the console / peers list until every
// node re-heartbeats — but online is always computed from
// last_seen, so a restored entry is shown offline, never
// resurrected as fake-online. Identity is the account token —
// one node, one account, no impersonation.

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
	dir   string // persistence dir; empty = memory only (tests)
}

func newNodeStore() *nodeStore { return &nodeStore{nodes: map[string]*nodeStatus{}} }

// nodeRegistryMaxAge prunes entries not seen for this long on
// load/save so revoked/renamed nodes do not accumulate forever.
const nodeRegistryMaxAge = 30 * 24 * time.Hour

func (ns *nodeStore) path() string { return filepath.Join(ns.dir, "mesh-nodes.json") }

// loadLocked restores the persisted registry. A corrupt file is
// quarantined aside and the registry starts empty (heartbeats
// refill it) rather than crashing the gateway.
func (ns *nodeStore) loadLocked() {
	if ns.dir == "" {
		return
	}
	b, err := os.ReadFile(ns.path())
	if err != nil {
		return
	}
	var list []*nodeStatus
	if err := json.Unmarshal(b, &list); err != nil {
		quarantine := ns.path() + ".corrupt-" + time.Now().Format("20060102-150405")
		_ = os.Rename(ns.path(), quarantine)
		log.Printf("musebridge: node registry corrupt, quarantined to %s", quarantine)
		return
	}
	cutoff := time.Now().Add(-nodeRegistryMaxAge)
	for _, n := range list {
		if n == nil || n.TokenID == "" || n.LastSeen.Before(cutoff) {
			continue
		}
		n.Online = false // recomputed from last_seen on every read
		ns.nodes[n.TokenID] = n
	}
}

// saveLocked persists the registry atomically. Failures are
// logged, not fatal: the in-memory registry stays authoritative
// for this run and the next heartbeat retries the write.
func (ns *nodeStore) saveLocked() {
	if ns.dir == "" {
		return
	}
	cutoff := time.Now().Add(-nodeRegistryMaxAge)
	list := make([]*nodeStatus, 0, len(ns.nodes))
	for id, n := range ns.nodes {
		if n.LastSeen.Before(cutoff) {
			delete(ns.nodes, id)
			continue
		}
		cp := *n
		cp.Online = false
		list = append(list, &cp)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].TokenID < list[j].TokenID })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		log.Printf("musebridge: node registry encode: %v", err)
		return
	}
	if err := os.MkdirAll(ns.dir, 0o700); err != nil {
		log.Printf("musebridge: node registry dir: %v", err)
		return
	}
	if err := atomicfile.Write(ns.path(), data, 0o600); err != nil {
		log.Printf("musebridge: node registry persist: %v", err)
	}
}

// nodeStaleAfter: three missed 60s heartbeats = offline.
const nodeStaleAfter = 3 * time.Minute

// ensureNodes lazily initializes the registry so a Server built
// outside NewServer (tests, embeddings) cannot nil-panic here.
func (s *Server) ensureNodes() {
	s.nodesOnce.Do(func() {
		if s.nodes == nil {
			s.nodes = newNodeStore()
		}
		s.nodes.dir = s.cfg.DataDir
		s.nodes.mu.Lock()
		s.nodes.loadLocked()
		s.nodes.mu.Unlock()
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
	s.nodes.saveLocked()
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
			"token_id": tok.ID, "name": tok.Name, "role": tok.Role, "device": tok.Device,
			"network_enabled": tok.NetworkEnabled, "online": false, "mesh": tok.Mesh.Normalized(),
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
