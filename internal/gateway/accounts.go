package gateway

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// accounts.go: the account-management view. The user manages Muse
// accounts connected to this PC; the credential underneath is an
// implementation detail that never reaches the UI. Existing token
// records are the account records (same id, name editable).

func (s *Server) accountsListHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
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
	currentTask := map[string]string{}
	for _, t := range snap.Tasks {
		if t.Status != "running" {
			continue
		}
		running[t.TokenID]++
		// Current task in plain words: what it says it is doing,
		// else the in-progress plan step, else the project name.
		label := t.Doing
		if label == "" && t.CurrentStep >= 1 && t.CurrentStep <= len(t.Plan) {
			label = t.Plan[t.CurrentStep-1].Title
		}
		if label == "" {
			label = t.Project
		}
		if label != "" {
			if t.Project != "" && label != t.Project {
				label = t.Project + " · " + label
			}
			currentTask[t.TokenID] = label
		}
		if t.LastActivityAt.After(last[t.TokenID]) {
			last[t.TokenID] = t.LastActivityAt
		}
	}
	hasKey := map[string]bool{}
	s.pair.mu.Lock()
	for _, pr := range s.pair.byID {
		if pr.AccountID != "" && pr.AccessKey != "" {
			hasKey[pr.AccountID] = true
		}
	}
	s.pair.mu.Unlock()
	accounts := []map[string]any{}
	for _, a := range list {
		state := "offline"
		if a.Status != token.StatusActive {
			state = "disabled"
		} else if running[a.ID] > 0 || time.Since(last[a.ID]) < 5*time.Minute && !last[a.ID].IsZero() {
			state = "online"
		}
		row := map[string]any{
			"id": a.ID, "name": a.Name, "role": a.Role, "scopes": a.Scopes, "roots": a.Roots,
			"state": state, "running_tasks": running[a.ID],
			"created_at": a.CreatedAt, "has_access_key": hasKey[a.ID],
			"network_enabled": a.NetworkEnabled, "mesh": a.Mesh.Normalized(),
		}
		if a.Device != "" {
			row["device"] = a.Device
		}
		if currentTask[a.ID] != "" {
			row["current_task"] = currentTask[a.ID]
		}
		if !last[a.ID].IsZero() {
			row["last_report"] = last[a.ID]
			row["last_activity"] = last[a.ID]
		}
		if a.Avatar != "" {
			if len(a.Avatar) > 8 && a.Avatar[:8] == "https://" {
				row["avatar_url"] = a.Avatar
			} else {
				row["avatar_url"] = "/local/v1/accounts/" + a.ID + "/avatar?s=" + s.session
			}
		}
		accounts = append(accounts, row)
	}
	s.pair.mu.Lock()
	s.pair.sweepLocked(time.Now())
	pending := []map[string]any{}
	for _, pr := range s.pair.byID {
		// One row per invite, including terminal rejected /
		// cancelled / expired rows (kept briefly so the user sees
		// what happened and can retry). Done invites become the
		// account row instead.
		if pr.State == "done" {
			continue
		}
		stage := pr.stage()
		row := map[string]any{
			"id": pr.ID, "name": pr.Name, "stage": stage,
			"scopes": pr.Scopes, "roots": pr.Roots,
			"expires_at": pr.ExpiresAt,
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
		if pr.NodeFingerprint != "" {
			row["node_fingerprint"] = pr.NodeFingerprint
		}
		if pr.Protocol != 0 {
			row["protocol"] = pr.Protocol
		}
		pending = append(pending, row)
	}
	s.pair.mu.Unlock()
	workspace, _ := s.roots.Dir("muse")
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts": accounts, "pending": pending,
		"workspace": workspace, "link_secret_set": s.linkSecretSet(),
	})
}

// accountsAddHandler mints an invite immediately: no name, no
// directory up front. The UI copies the invite sentence; Muse
// knocks with its own name/avatar/device; permissions (default
// read-only, exec never pre-checked) and directories are chosen
// at approval time, before anything is granted.
func (s *Server) accountsAddHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name := "待加入的 Muse"
	if r.ContentLength > 0 {
		var req struct {
			Name string `json:"name"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Name != "" {
			name = req.Name
		}
	}
	s.createPairing(w, r, tokenRequest{
		Name: name, Search: true, Read: true, Write: false, Exec: false,
	})
}

func (s *Server) accountsUpdateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// Partial update: toolbar chips change one thing at a time
	// (a scope, the workspace) and rename changes only the name;
	// omitted fields keep their current values.
	var req struct {
		Name           *string   `json:"name"`
		Search         *bool     `json:"search"`
		Read           *bool     `json:"read"`
		Write          *bool     `json:"write"`
		Exec           *bool     `json:"exec"`
		Roots          *[]string `json:"roots"`
		NetworkEnabled *bool     `json:"network_enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	cur, err := s.tokens.Get(r.PathValue("id"))
	if err != nil || cur == nil {
		writeAPIError(w, http.StatusNotFound, "这个账号不存在了，刷新看看")
		return
	}
	name := cur.Name
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		name = strings.TrimSpace(*req.Name)
	}
	scopes := cur.Scopes
	if req.Search != nil {
		scopes.Search = *req.Search
	}
	if req.Read != nil {
		scopes.Read = *req.Read
	}
	if req.Write != nil {
		scopes.Write = *req.Write
	}
	if req.Exec != nil {
		scopes.Exec = *req.Exec
	}
	roots := cur.Roots
	if req.Roots != nil {
		roots = s.resolveTokenRoots(*req.Roots)
	}
	if cur.EffectiveRole() == token.RoleReviewer {
		// Reviewer identity: rename only. Scopes/roots are
		// forced empty in the store; never validate them as a
		// worker account (that would refuse every rename) and
		// never let this form widen it. Networking is refused
		// outright (before any partial update): a reviewer is
		// not a Link node. Turning it off stays allowed so
		// legacy widened state can be cleared.
		if req.NetworkEnabled != nil && *req.NetworkEnabled {
			writeAPIError(w, http.StatusBadRequest, "审查者身份不能开启组网（network）：它不是节点，只能看审查队列和裁决")
			return
		}
		scopes, roots = token.Scopes{}, []string{}
	} else {
		if err := token.ValidateCreate(name, scopes, roots); err != nil {
			writeError(w, err)
			return
		}
		if err := s.validateTokenRoots(r.Context(), roots); err != nil {
			writeError(w, err)
			return
		}
	}
	tok, err := s.tokens.Update(r.PathValue("id"), name, scopes, roots)
	if err != nil {
		if errors.Is(err, token.ErrTokenNotFound) {
			writeAPIError(w, http.StatusNotFound, "这个账号不存在了，刷新看看")
			return
		}
		writeError(w, err)
		return
	}
	if req.NetworkEnabled != nil {
		if err := s.tokens.SetNetworkEnabled(tok.ID, *req.NetworkEnabled); err != nil {
			writeError(w, err)
			return
		}
		tok.NetworkEnabled = *req.NetworkEnabled
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": tok.Name, "network_enabled": tok.NetworkEnabled})
}

// accountAccessKeyHandler returns the freshly minted access key
// once (memory only) for the user to paste into Muse's official
// connector card, then clears it.
func (s *Server) accountAccessKeyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := r.PathValue("id")
	if s.tokens != nil {
		if cur, err := s.tokens.Get(id); err == nil && cur.EffectiveRole() == token.RoleReviewer {
			writeAPIError(w, http.StatusConflict, "审查者令牌不在这里显示：只能在设置页一键轮换并下发到节点")
			return
		}
	}
	s.pair.mu.Lock()
	key := ""
	for _, pr := range s.pair.byID {
		if pr.AccountID == id && pr.AccessKey != "" {
			key = pr.AccessKey
			pr.AccessKey = ""
			break
		}
	}
	s.pair.mu.Unlock()
	if key == "" {
		writeAPIError(w, http.StatusGone, "接入密钥已复制过或已过期，点重置密钥生成新的")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_key": key})
}

// accountAccessKeyResetHandler rotates the account credential and
// returns the new access key once; the old key stops working.
func (s *Server) accountAccessKeyResetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if cur, err := s.tokens.Get(r.PathValue("id")); err == nil && cur.EffectiveRole() == token.RoleReviewer {
		// Rotating here would hand the reviewer plaintext back
		// in the response — the exact leak provision avoids.
		writeAPIError(w, http.StatusConflict, "审查者令牌只能在设置页一键轮换并下发到节点，这里不重置、也不回明文")
		return
	}
	_, plaintext, err := s.tokens.Rotate(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_key": plaintext})
}

// workspacesHandler lists Codex-style workspaces: folders under the
// base workspace directory, plus recently used ones (account roots).
func (s *Server) workspacesHandler(w http.ResponseWriter, r *http.Request) {
	base, _ := s.roots.Dir("muse")
	folders := []string{}
	if entries, err := os.ReadDir(base); err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				folders = append(folders, e.Name())
			}
		}
	}
	sort.Strings(folders)
	recent := []string{}
	seen := map[string]bool{}
	list, _ := s.tokens.List()
	for _, a := range list {
		for _, root := range a.Roots {
			if rel, err := filepath.Rel(base, root); err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !seen[rel] {
				seen[rel] = true
				recent = append(recent, rel)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"base": base, "folders": folders, "recent": recent})
}

// workspaceCreateHandler creates a new project folder as a workspace.
func (s *Server) workspaceCreateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || strings.ContainsAny(name, `/\:*?"<>|`) || name == "." || name == ".." {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "项目名不能含路径符号"})
		return
	}
	base, _ := s.roots.Dir("muse")
	if err := os.MkdirAll(filepath.Join(base, name), 0o755); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "workspace": name})
}

// workspacePickHandler pops the native Windows folder picker on
// the user's desktop (gateway runs in the interactive session)
// and returns the chosen folder relative to the workspace base.
// Picking outside the base is refused: roots must stay inside
// the authorized workspace.
func (s *Server) workspacePickHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	base, _ := s.roots.Dir("muse")
	script := "Add-Type -AssemblyName System.Windows.Forms; " +
		"$d = New-Object System.Windows.Forms.FolderBrowserDialog; " +
		"$d.Description = '选择工作区文件夹'; " +
		"$d.SelectedPath = '" + strings.ReplaceAll(base, "'", "''") + "'; " +
		"if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { $d.SelectedPath }"
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-STA", "-Command", script)
	procwin.Hide(cmd) // console hidden; the picker dialog itself shows
	out, err := cmd.Output()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "文件夹选择框没打开"})
		return
	}
	picked := strings.TrimSpace(string(out))
	if picked == "" {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	}
	rel, err := filepath.Rel(base, picked)
	if err != nil || strings.HasPrefix(rel, "..") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "只能选工作区里面的文件夹：" + base})
		return
	}
	if rel == "." {
		rel = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": filepath.ToSlash(rel), "path": picked})
}
