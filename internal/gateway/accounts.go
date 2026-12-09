package gateway

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/onboard"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// accounts.go: the account-management view. The user manages Muse
// accounts connected to this PC; the credential underneath is an
// implementation detail that never reaches the UI. Existing token
// records are the account records (same id, name editable).

var peerCache struct {
	sync.Mutex
	at    time.Time
	peers []onboard.Peer
}

func cachedPeers() []onboard.Peer {
	peerCache.Lock()
	defer peerCache.Unlock()
	if time.Since(peerCache.at) < 8*time.Second && peerCache.peers != nil {
		return peerCache.peers
	}
	peerCache.peers = onboard.Peers()
	peerCache.at = time.Now()
	if peerCache.peers == nil {
		peerCache.peers = []onboard.Peer{}
	}
	return peerCache.peers
}

func (s *Server) accountsListHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	list, err := s.tokens.List()
	if err != nil {
		writeError(w, err)
		return
	}
	snap := s.act.Snapshot(50)
	last := map[string]time.Time{}
	for _, rep := range snap.Reports {
		if _, seen := last[rep.TokenID]; !seen {
			last[rep.TokenID] = rep.At
		}
	}
	running := map[string]int{}
	for _, t := range snap.Tasks {
		if t.Status == "running" {
			running[t.TokenID]++
		}
	}
	accounts := []map[string]any{}
	for _, a := range list {
		state := "offline"
		if a.Status != token.StatusActive {
			state = "disabled"
		} else if running[a.ID] > 0 || time.Since(last[a.ID]) < 5*time.Minute && !last[a.ID].IsZero() {
			state = "online"
		}
		row := map[string]any{
			"id": a.ID, "name": a.Name, "scopes": a.Scopes, "roots": a.Roots,
			"state": state, "running_tasks": running[a.ID],
			"created_at": a.CreatedAt,
		}
		if !last[a.ID].IsZero() {
			row["last_report"] = last[a.ID]
		}
		if a.Avatar != "" {
			if len(a.Avatar) > 8 && a.Avatar[:8] == "https://" {
				row["avatar_url"] = a.Avatar
			} else {
				row["avatar_url"] = "/local/v1/accounts/" + a.ID + "/avatar"
			}
		}
		accounts = append(accounts, row)
	}
	peers := cachedPeers()
	peerNames := map[string]bool{}
	for _, p := range peers {
		peerNames[p.Name] = true
	}
	s.pair.mu.Lock()
	pending := []map[string]any{}
	for _, pr := range s.pair.byID {
		if time.Now().After(pr.ExpiresAt) && pr.State != "done" {
			continue
		}
		if pr.State == "done" || pr.State == "rejected" {
			continue
		}
		newPeers := []string{}
		for _, p := range peers {
			if !pr.PeersBefore[p.Name] {
				newPeers = append(newPeers, p.Name)
			}
		}
		stage := "waiting_join" // step 1: join tailnet, then knock
		if pr.State == "waiting_approval" || pr.State == "decided" {
			stage = "waiting_approval" // step 2: approve access
		}
		row := map[string]any{
			"id": pr.ID, "name": pr.Name, "stage": stage,
			"scopes": pr.Scopes, "roots": pr.Roots,
			"expires_at": pr.ExpiresAt, "new_peers": newPeers,
		}
		if pr.ReportedName != "" {
			row["reported_name"] = pr.ReportedName
		}
		if pr.Avatar != "" {
			row["avatar_url"] = pr.Avatar
		}
		if pr.Device != "" {
			row["device"] = pr.Device
		}
		pending = append(pending, row)
	}
	s.pair.mu.Unlock()
	workspace, _ := s.roots.Dir("muse")
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts": accounts, "pending": pending,
		"workspace": workspace, "tailnet_peers": peers,
	})
}

// accountsAddHandler starts the two-step wizard: name only. Step 1
// the new Muse joins the tailnet and knocks; step 2 the user picks
// permissions/directories and approves. Defaults are prefilled.
func (s *Server) accountsAddHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// Reuse pairing creation with default permissions; the approval
	// step can still change them before anything is granted.
	s.createPairing(w, r, tokenRequest{
		Name: req.Name, Search: true, Read: true, Write: true, Exec: false,
	})
}

func (s *Server) accountsUpdateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req tokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	roots := s.resolveTokenRoots(req.Roots)
	scopes := token.Scopes{Search: req.Search, Read: req.Read, Write: req.Write, Exec: req.Exec}
	if err := token.ValidateCreate(req.Name, scopes, roots); err != nil {
		writeError(w, err)
		return
	}
	if err := s.validateTokenRoots(r.Context(), roots); err != nil {
		writeError(w, err)
		return
	}
	tok, err := s.tokens.Update(r.PathValue("id"), req.Name, scopes, roots)
	if err != nil {
		if errors.Is(err, token.ErrTokenNotFound) {
			http.Error(w, "这个账号不存在了，刷新看看", http.StatusNotFound)
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": tok.Name})
}
