package gateway

import (
	"net/http"
	"strings"

	"github.com/ASTACLE/MuseBridge/internal/onboard"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// onboard_handlers.go: the first-run guide's local routes. The
// wizard checks the environment (EasyTier main channel, embedded
// 1MCP), creates a token and generates the text for Muse, then
// waits for the report + list verification. All local-only.

// localOnboardStatusHandler answers GET /local/v1/onboard/status:
// guide done flag, EasyTier state, 1MCP reachability, autostart.
func (s *Server) localOnboardStatusHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if dir, ok := s.roots.Dir("muse"); ok {
		onboard.EnsureMCPAt(s.cfg.DataDir, dir)
	}
	mcpOK := false
	mcpTools := 0
	if tools, err := s.mcp.ToolsList(r.Context()); err == nil {
		mcpOK = true
		mcpTools = len(tools)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"done":      onboard.LoadState(s.cfg.DataDir).Done,
		"easytier":  s.extraStatus(),
		"mcp":       map[string]any{"reachable": mcpOK, "tools": mcpTools, "upgrade": onboard.UpgradeState()},
		"autostart": onboard.AutostartEnabled(),
		"roots":     s.roots.Aliases(),
	})
}

// localEasyTierStopHandler pauses the EasyTier main channel.
func (s *Server) localEasyTierStopHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.stopExtra()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "easytier": s.extraStatus()})
}

// localEasyTierStartHandler resumes the EasyTier main channel.
func (s *Server) localEasyTierStartHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.ExtraAddr == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "未配置 EasyTier 监听地址"})
		return
	}
	if err := s.startExtra(); err != nil {
		// Interface not ready yet: keep retrying in the
		// background instead of staying down until the next
		// manual click.
		s.extraMu.Lock()
		s.extraOff = false
		s.extraMu.Unlock()
		go s.retryExtra()
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "easytier": s.extraStatus()})
}

type onboardTokenRequest struct {
	Name string `json:"name"`
}

// localOnboardTokenHandler answers POST /local/v1/onboard/token:
// create a full-scope token for this Muse and generate the text
// the user copies to it. The plaintext rides inside the text.
func (s *Server) localOnboardTokenHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req onboardTokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Muse"
	}
	if s.gatewayURL() == "" {
		// The copied text embeds the gateway address; minting a
		// token for a text pointing nowhere strands the new Muse
		// and leaves an orphan credential. Refuse up front.
		writeAPIError(w, http.StatusConflict, "还没配置 EasyTier 监听地址：先设 MUSEBRIDGE_EXTRA_ADDR 或 config.json 的 extra_addr，再生成接入文本")
		return
	}
	// EasyTier (Link) is the only channel.
	var roots []string
	if dir, ok := s.roots.Dir("muse"); ok {
		roots = []string{dir}
	}
	tok, plaintext, err := s.tokens.Create(name, token.Scopes{
		Search: true, Read: true, Write: true, Exec: true,
	}, roots)
	if err != nil {
		writeError(w, err)
		return
	}
	gatewayURL := s.gatewayURL()
	writeJSON(w, http.StatusOK, map[string]any{
		"token_id":    tok.ID,
		"name":        name,
		"gateway_url": gatewayURL,
		"text":        onboard.GenerateText(gatewayURL, plaintext, name),
	})
}

// localOnboardVerifyHandler answers GET
// /local/v1/onboard/verify?token_id=: has this Muse reported, and
// has it listed the workspace successfully?
func (s *Server) localOnboardVerifyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tokenID := r.URL.Query().Get("token_id")
	seen := s.act.SeenFor(tokenID)
	reported, listed := seen.Reported, seen.Listed
	snap := s.act.Snapshot(50)
	for _, rep := range snap.Reports {
		if rep.TokenID == tokenID {
			reported = true
		}
	}
	for _, e := range snap.Events {
		if e.TokenID == tokenID && e.Tool == "list" && e.Status == "ok" {
			listed = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reported": reported, "listed": listed,
		"connected": reported && listed,
	})
}

type onboardAutostartRequest struct {
	Enabled bool `json:"enabled"`
}

// localOnboardAutostartHandler answers POST
// /local/v1/onboard/autostart: toggle start-on-login.
func (s *Server) localOnboardAutostartHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req onboardAutostartRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := onboard.SetAutostart(req.Enabled); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"autostart": onboard.AutostartEnabled()})
}

// localOnboardDoneHandler answers POST /local/v1/onboard/done:
// mark the guide finished so later launches open the dashboard.
func (s *Server) localOnboardDoneHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := onboard.SaveState(s.cfg.DataDir, onboard.State{Done: true}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// localConnectFileHandler serves the generic drag-to-Muse file.
func (s *Server) localConnectFileHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="MuseBridge-接入说明.md"`)
	_, _ = w.Write([]byte(onboard.ConnectFile()))
}

// pairingFor builds the mb1. string for a freshly minted token.
// The gateway inside is the EasyTier Link address first (see
// gatewayURL), the EasyTier Link address.
func (s *Server) pairingFor(plaintext string) string {
	return onboard.PairingString(s.gatewayURL(), plaintext)
}

func (s *Server) localMCPUpgradeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": onboard.StartUpgradeMCP()})
}

func (s *Server) localMCPRestartHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	dir, _ := s.roots.Dir("muse")
	writeJSON(w, http.StatusOK, map[string]any{"reachable": onboard.EnsureMCPAt(s.cfg.DataDir, dir)})
}
