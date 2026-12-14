package gateway

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"

	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// registerRoutes wires the route table: health (unauthenticated, it
// returns only ok and the API version), the progress-report route
// (any valid token; it is the bootstrap for the report-or-no-call
// rule), the file/exec gateway behind token auth + operation switch
// + tool tier + fresh report, the local routes under /local/v1/
// (never under /api/v1/: a Muse asking /api/v1/ for token
// management gets 404), and the embedded frontend.
func (s *Server) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/health", healthHandler)
	mux.HandleFunc("/api/v1/report", s.requireAuth(s.reportHandler))
	mux.HandleFunc("/api/v1/roots", s.requireAuth(s.rootsHandler))
	mux.HandleFunc("/api/v1/whoami", s.requireAuth(func(w http.ResponseWriter, r *http.Request, tok *token.Token) {
		// Auth-only identity check for node tools: no MCP, no file
		// access, just "this key is valid and belongs to X".
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "token_id": tok.ID, "name": tok.Name})
	}))
	mux.HandleFunc("/api/v1/watchdog/tasks", s.requireAuth(s.watchdogTasksHandler))
	mux.HandleFunc("/api/v1/watchdog/claim", s.requireAuth(s.watchdogClaimHandler))
	mux.HandleFunc("/api/v1/heartbeat", s.requireAuth(s.heartbeatHandler))
	mux.HandleFunc("/api/v1/approvals/review-queue", s.requireAuth(s.reviewQueueHandler))
	mux.HandleFunc("/api/v1/approvals/{id}/review", s.requireAuth(s.reviewVerdictHandler))
	mux.HandleFunc("/api/v1/node/status", s.requireAuth(s.nodeStatusHandler))
	mux.HandleFunc("/local/v1/nodes", s.localNodesHandler)
	mux.HandleFunc("/api/v1/mesh/peers", s.requireAuth(s.meshPeersHandler))
	mux.HandleFunc("/api/v1/mesh/send-file", s.requireAuth(s.meshSendFileHandler))
	mux.HandleFunc("/api/v1/mesh/files/{id}", s.requireAuth(s.meshDownloadHandler))
	mux.HandleFunc("/api/v1/mesh/submit", s.requireAuth(s.meshNodeSubmitHandler))
	mux.HandleFunc("/api/v1/mesh/jobs/{id}", s.requireAuth(s.meshJobGetHandler))
	mux.HandleFunc("/api/v1/node/jobs/claim", s.requireAuth(s.meshClaimHandler))
	mux.HandleFunc("/api/v1/node/jobs/{id}/result", s.requireAuth(s.meshResultHandler))
	mux.HandleFunc("/local/v1/accounts/{id}/mesh", s.localMeshPermsHandler)
	mux.HandleFunc("/local/v1/mesh/jobs", s.localMeshJobsHandler)
	mux.HandleFunc("/local/v1/mesh/jobs/{id}/approve", s.localMeshDecideHandler(true))
	mux.HandleFunc("/local/v1/mesh/jobs/{id}/reject", s.localMeshDecideHandler(false))
	mux.HandleFunc("/local/v1/mesh/audit", s.localMeshAuditHandler)
	mux.HandleFunc("/api/v1/list", s.requireOp(token.OpRead, "list", s.listHandler))
	mux.HandleFunc("/api/v1/read", s.requireOp(token.OpRead, "read", s.readHandler))
	mux.HandleFunc("/api/v1/write", s.requireOp(token.OpWrite, "write", s.writeHandler))
	mux.HandleFunc("/api/v1/mkdir", s.requireOp(token.OpWrite, "mkdir", s.mkdirHandler))
	mux.HandleFunc("/api/v1/search", s.requireOp(token.OpSearch, "search", s.searchHandler))
	mux.HandleFunc("/api/v1/exec", s.requireOp(token.OpExec, "exec", s.execSubmitHandler))
	// Checking and cancelling a running job only need a valid
	// token with the exec switch: cancel is a safety control and
	// must not be trapped by tool tiers or a stale report.
	mux.HandleFunc("/api/v1/exec/{job_id}", s.requireScope(token.OpExec, s.execGetHandler))
	mux.HandleFunc("/api/v1/exec/{job_id}/cancel", s.requireScope(token.OpExec, s.execCancelHandler))
	mux.HandleFunc("/local/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.tokensListHandler(w, r)
		case http.MethodPost:
			s.tokensCreateHandler(w, r)
		default:
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})
	mux.HandleFunc("/local/v1/tokens/{id}/rotate", s.tokensRotateHandler)
	mux.HandleFunc("/local/v1/tokens/{id}/disable", s.tokensDisableHandler)
	mux.HandleFunc("/local/v1/tokens/{id}/enable", s.tokensEnableHandler)
	mux.HandleFunc("/local/v1/tokens/{id}/revoke", s.tokensRevokeHandler)
	// Local console routes: the machine's own UI only, no Bearer
	// token. Exec runs under a token picked by name; files stay
	// inside the roots; logs are read-only; activity/settings feed
	// the floating window and the tool catalog.
	mux.HandleFunc("/local/v1/exec", s.localExecSubmitHandler)
	mux.HandleFunc("/local/v1/exec/{job_id}", s.localExecGetHandler)
	mux.HandleFunc("/local/v1/exec/{job_id}/cancel", s.localExecCancelHandler)
	mux.HandleFunc("/local/v1/jobs", s.localJobsHandler)
	mux.HandleFunc("/local/v1/logs", s.localLogsHandler)
	mux.HandleFunc("/local/v1/files/list", s.localFilesListHandler)
	mux.HandleFunc("/local/v1/files/read", s.localFilesReadHandler)
	mux.HandleFunc("/local/v1/files/search", s.localFilesSearchHandler)
	mux.HandleFunc("/local/v1/tools", s.localToolsHandler)
	mux.HandleFunc("/local/v1/connection", s.localConnectionHandler)
	mux.HandleFunc("/local/v1/activity", s.localActivityHandler)
	mux.HandleFunc("/local/v1/stall-stats", s.localStallStatsHandler)
	mux.HandleFunc("/local/v1/approvals", s.localApprovalsHandler)
	mux.HandleFunc("/local/v1/approvals/{id}/approve", s.localApprovalDecideHandler(true))
	mux.HandleFunc("/local/v1/approvals/{id}/reject", s.localApprovalDecideHandler(false))
	mux.HandleFunc("/local/v1/grants/{id}/revoke", s.localGrantRevokeHandler)
	mux.HandleFunc("/local/v1/security-stats", s.localSecurityStatsHandler)
	mux.HandleFunc("/local/v1/auto-review/resume", s.localAutoReviewResumeHandler)
	mux.HandleFunc("/local/v1/events", s.localEventsHandler)
	mux.HandleFunc("/local/v1/tasks/{id}/changes", s.localTaskChangesHandler)
	mux.HandleFunc("/local/v1/tasks/{id}/undo", s.localTaskUndoHandler)
	mux.HandleFunc("/local/v1/tasks/{id}/control", s.localTaskControlHandler)
	mux.HandleFunc("/local/v1/tasks/{id}/checkpoint", s.localTaskCheckpointHandler)
	mux.HandleFunc("/local/v1/tasks/{id}", s.localTaskDeleteHandler)
	mux.HandleFunc("/local/v1/tasks/{id}/delete", s.localTaskDeleteHandler)
	mux.HandleFunc("/local/v1/tasks-clear-finished", s.localTasksClearFinishedHandler)
	mux.HandleFunc("/local/v1/settings", s.localSettingsHandler)
	mux.HandleFunc("/api/v1/elevated/diagnose", s.requireOp(token.OpExec, "exec", s.diagnoseCreateHandler))
	mux.HandleFunc("/api/v1/elevated/{id}", s.requireScope(token.OpExec, s.diagnoseGetHandler))
	mux.HandleFunc("/local/v1/elevated", s.localElevatedHandler)
	mux.HandleFunc("/local/v1/elevated/{id}/approve", s.localElevatedDecideHandler)
	mux.HandleFunc("/local/v1/elevated/{id}/reject", s.localElevatedDecideHandler)
	mux.HandleFunc("/local/v1/settings/port", s.localPortHandler)
	mux.HandleFunc("/local/v1/window/main", s.localWindowMainHandler)
	mux.HandleFunc("/local/v1/connect-file", s.localConnectFileHandler)
	mux.HandleFunc("/local/v1/pairing", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.localPairingListHandler(w, r)
		} else {
			s.localPairingCreateHandler(w, r)
		}
	})
	mux.HandleFunc("/local/v1/accounts", s.accountsListHandler)
	mux.HandleFunc("/local/v1/workspaces", s.workspacesHandler)
	mux.HandleFunc("/local/v1/workspaces/create", s.workspaceCreateHandler)
	mux.HandleFunc("/local/v1/workspaces/pick", s.workspacePickHandler)
	mux.HandleFunc("/local/v1/accounts/add", s.accountsAddHandler)
	mux.HandleFunc("/local/v1/accounts/{id}/update", s.accountsUpdateHandler)
	mux.HandleFunc("/local/v1/accounts/{id}/disable", s.tokensDisableHandler)
	mux.HandleFunc("/local/v1/accounts/{id}/enable", s.tokensEnableHandler)
	mux.HandleFunc("/local/v1/accounts/{id}/remove", s.tokensRevokeHandler)
	mux.HandleFunc("/local/v1/accounts/{id}/avatar", s.accountAvatarHandler)
	mux.HandleFunc("/local/v1/accounts/{id}/access-key", s.accountAccessKeyHandler)
	mux.HandleFunc("/local/v1/accounts/{id}/access-key/reset", s.accountAccessKeyResetHandler)
	mux.HandleFunc("/local/v1/pairing/{id}/cancel", s.localPairingCancelHandler)
	mux.HandleFunc("/local/v1/pairing/{id}/copy", s.localPairingCopyHandler)
	mux.HandleFunc("/local/v1/pairing/{id}/approve", s.localPairingDecideHandler)
	mux.HandleFunc("/local/v1/pairing/{id}/reject", s.localPairingDecideHandler)
	mux.HandleFunc("/api/v1/pairing/exchange", s.pairingExchangeHandler)
	mux.HandleFunc("/api/v2/pairing/exchange", s.pairingExchangeV2Handler)
	mux.HandleFunc("/local/v1/settings/link-secret", s.localLinkSecretHandler)
	mux.HandleFunc("/local/v1/signing-keys", s.localSigningKeysHandler)
	mux.HandleFunc("/local/v1/self-update/verify", s.localSelfUpdateVerifyHandler)
	mux.HandleFunc("/local/v1/plugins/remove", s.localPluginRemoveHandler)
	mux.HandleFunc("/local/v1/market", s.localMarketHandler)
	mux.HandleFunc("/local/v1/market/switch", s.localMarketSwitchHandler)
	mux.HandleFunc("/local/v1/market/test", s.localMarketTestHandler)
	mux.HandleFunc("/local/v1/github-sync", s.localGitHubSyncHandler)
	mux.HandleFunc("/local/v1/github-sync/install", s.localGitHubSyncInstallHandler)
	mux.HandleFunc("/local/v1/github-sync/sync", s.localGitHubSyncNowHandler)
	mux.HandleFunc("/local/v1/github-sync/disconnect", s.localGitHubSyncDisconnectHandler)
	mux.HandleFunc("/local/v1/mcp/upgrade", s.localMCPUpgradeHandler)
	mux.HandleFunc("/local/v1/onemcp/settings", s.localOneMCPSettingsHandler)
	mux.HandleFunc("/local/v1/onemcp/update", s.localOneMCPUpdateHandler)
	mux.HandleFunc("/local/v1/mcp/restart", s.localMCPRestartHandler)
	mux.HandleFunc("/local/v1/onboard/status", s.localOnboardStatusHandler)
	mux.HandleFunc("/local/v1/easytier/stop", s.localEasyTierStopHandler)
	mux.HandleFunc("/local/v1/easytier/start", s.localEasyTierStartHandler)
	mux.HandleFunc("/local/v1/onboard/token", s.localOnboardTokenHandler)
	mux.HandleFunc("/local/v1/onboard/verify", s.localOnboardVerifyHandler)
	mux.HandleFunc("/local/v1/onboard/autostart", s.localOnboardAutostartHandler)
	mux.HandleFunc("/local/v1/onboard/done", s.localOnboardDoneHandler)
	mux.HandleFunc("/", s.frontendHandler)
}

// healthHandler answers GET /api/v1/health with ok and the API version.
// It exposes no directories, tokens, or machine details.
func healthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": config.APIVersion,
	})
}

// writeJSON is the single JSON exit. Error payloads (a map carrying
// an "error" message) automatically gain a stable machine-readable
// "code" derived from the status, so every API error has the same
// shape: {"error": "<human message>", "code": "<stable code>"} plus
// any extra fields the handler added. Clients must branch on code,
// never on the message text.
func writeJSON(w http.ResponseWriter, status int, v any) {
	if m, ok := v.(map[string]any); ok {
		if _, isErr := m["error"]; isErr {
			if _, hasCode := m["code"]; !hasCode {
				cp := make(map[string]any, len(m)+1)
				for k, val := range m {
					cp[k] = val
				}
				cp["code"] = errorCodeForStatus(status)
				v = cp
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeAPIError writes the unified error shape. It replaces
// http.Error, whose plain-text body forced every client to guess.
func writeAPIError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func errorCodeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusRequestTimeout:
		return "request_timeout"
	case http.StatusConflict:
		return "conflict"
	case http.StatusGone:
		return "gone"
	case http.StatusPreconditionFailed:
		return "precondition_failed"
	case http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusNotImplemented:
		return "not_implemented"
	case http.StatusBadGateway:
		return "bad_gateway"
	case http.StatusServiceUnavailable:
		return "service_unavailable"
	default:
		if status >= 500 {
			return "internal_error"
		}
		return "error"
	}
}

// frontendHandler serves the embedded React build. Unknown paths fall
// back to index.html so client-side navigation keeps working; /api/*
// paths that do not exist stay 404 instead. index.html gets the
// session token injected as a meta tag (see security.go) and is
// never cached, so a rotated token takes effect on reload.
func (s *Server) frontendHandler(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/local/") {
		writeAPIError(w, http.StatusNotFound, "not found")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	if _, err := fs.Stat(frontendFS, path); err != nil {
		path = "index.html"
	}
	if path == "index.html" {
		// index.html carries the /local/ session token: only serve
		// it to sources allowed on /local/ (loopback + Osaka relay
		// member). Any other Link node fetching the page must not
		// walk away with the local-console credential.
		if !s.localSourceAllowed(r) {
			writeAPIError(w, http.StatusForbidden, "local UI is loopback only")
			return
		}
		b, err := fs.ReadFile(frontendFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		meta := `<meta name="mb-session" content="` + s.session + `">`
		html := strings.Replace(string(b), "</head>", meta+"</head>", 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(html))
		return
	}
	fileServer.ServeHTTP(w, r)
}
