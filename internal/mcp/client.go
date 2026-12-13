// Package mcp is the 1MCP client: the gateway talks to 1MCP on the PC
// through the Tailscale Serve address (https, Streamable HTTP /
// JSON-RPC). Direct loopback (:3050) is NOT usable: 1MCP 0.40.3 refuses
// dc tools from loopback sessions with -32000
// interaction_capacity_exceeded, while Serve sessions go through the
// modern bridge and work (design doc section 1.4). The client never
// uses the machine proxy for this address: the PC's proxy would send
// the tailnet address to FlClash instead of the tailnet.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// lowPriorityKey marks bulk background work (gateway-side search:
// thousands of sequential calls on this one serialized client).
// Low-priority calls yield while any interactive call is waiting for
// the lock, so a long search cannot starve list/read/exec.
type lowPriorityKey struct{}

// WithLowPriority returns a context whose tool calls yield to
// interactive calls waiting on the same client.
func WithLowPriority(ctx context.Context) context.Context {
	return context.WithValue(ctx, lowPriorityKey{}, true)
}

func isLowPriority(ctx context.Context) bool {
	v, _ := ctx.Value(lowPriorityKey{}).(bool)
	return v
}

// Client is a minimal MCP Streamable HTTP client for one 1MCP server.
// Calls are serialized: 1MCP backends are single-threaded enough that
// concurrent tool calls on one session are not worth the risk.
type Client struct {
	gate     func(name string) error
	endpoint string
	// rediscover, when set, re-resolves the 1MCP endpoint (Tailscale
	// Serve address) on demand. It runs when the client still holds
	// the placeholder endpoint or when connecting to the current
	// endpoint fails, so starting MuseBridge before Tailscale is up
	// (autostart race, wake from sleep) recovers on the next call
	// instead of staying broken until the app is restarted.
	rediscover func() string
	http       *http.Client
	mu         sync.Mutex
	// waiters counts interactive calls blocked on mu; low-priority
	// calls check it before taking the lock and yield while > 0.
	waiters atomic.Int32
	session string
	nextID  int
	inited  bool
}

// NewClient builds a client for the given 1MCP HTTP endpoint
// (for example "https://<tailscale-host>:9443/mcp").
func NewClient(endpoint string) *Client {
	return &Client{
		endpoint: endpoint,
		http: &http.Client{
			Transport: &http.Transport{Proxy: nil},
			Timeout:   120 * time.Second,
		},
	}
}

// SetRediscover installs the endpoint re-resolution hook (see the
// rediscover field). Passing nil disables it.
func (c *Client) SetRediscover(f func() string) { c.rediscover = f }

// Endpoint returns the endpoint the client currently talks to. It
// can change after a successful rediscovery.
func (c *Client) Endpoint() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.endpoint
}

// isPlaceholderEndpoint reports whether the endpoint is still the
// unresolved placeholder from config.DefaultMCPAddr.
func isPlaceholderEndpoint(endpoint string) bool {
	return strings.Contains(endpoint, "<tailscale-host>")
}

// tryRediscoverLocked re-resolves the endpoint once. It swaps the
// endpoint (and drops any session) only when discovery returns a
// different, non-empty address. Caller must hold c.mu; discovery is
// a short local CLI call, and calls are serialized anyway.
func (c *Client) tryRediscoverLocked() bool {
	if c.rediscover == nil {
		return false
	}
	addr := c.rediscover()
	if addr == "" || addr == c.endpoint {
		return false
	}
	log.Printf("musebridge: 1MCP endpoint rediscovered")
	c.endpoint = addr
	c.session = ""
	c.inited = false
	return true
}

// rpcError is a JSON-RPC error object returned by 1MCP.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// rpcResponse is one JSON-RPC response message.
type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// post sends one JSON-RPC request and returns the matching response.
// The response may arrive as plain JSON or as SSE ("data:" lines).
func (c *Client) post(ctx context.Context, method string, params any) (*rpcResponse, error) {
	c.nextID++
	id := c.nextID
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("mcp-session-id", c.session)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("1MCP %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if sid := resp.Header.Get("mcp-session-id"); sid != "" {
		c.session = sid
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("1MCP %s: read response: %w", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		log.Printf("musebridge: 1MCP %s HTTP %d: %s", method, resp.StatusCode, truncate(string(raw), 500))
		return nil, fmt.Errorf("1MCP %s: HTTP %d: %s", method, resp.StatusCode, truncate(string(raw), 300))
	}
	r, err := parseResponse(raw, id)
	if err != nil {
		log.Printf("musebridge: 1MCP %s response error: %v (raw %.500s)", method, err, raw)
	}
	return r, err
}

// notify sends one JSON-RPC notification (no id, no response body
// expected). A transport or HTTP error means 1MCP is unreachable.
func (c *Client) notify(ctx context.Context, method string) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("mcp-session-id", c.session)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("1MCP %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if sid := resp.Header.Get("mcp-session-id"); sid != "" {
		c.session = sid
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("1MCP %s: HTTP %d", method, resp.StatusCode)
	}
	return nil
}

// parseResponse pulls the response with the wanted id out of plain JSON
// or SSE text. 1MCP answers tools/call with an SSE stream; a bare JSON
// object is accepted too.
func parseResponse(raw []byte, wantID int) (*rpcResponse, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var r rpcResponse
		if err := json.Unmarshal(trimmed, &r); err != nil {
			return nil, fmt.Errorf("1MCP: bad JSON response: %w", err)
		}
		return checkError(&r)
	}
	var last *rpcResponse
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1024*1024), 64<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var r rpcResponse
		if err := json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &r); err != nil {
			continue
		}
		last = &r
		var rid int
		if err := json.Unmarshal(r.ID, &rid); err == nil && rid == wantID {
			return checkError(&r)
		}
	}
	if last != nil {
		return checkError(last)
	}
	return nil, fmt.Errorf("1MCP: empty response")
}

func checkError(r *rpcResponse) (*rpcResponse, error) {
	if r.Error != nil {
		return nil, fmt.Errorf("1MCP: code %d: %s", r.Error.Code, r.Error.Message)
	}
	return r, nil
}

// Reset drops the stored MCP session id and the initialized flag, so
// the next call opens a fresh session. Used when 1MCP was restarted:
// the old session id is dead server-side and every call on it fails
// until the client re-initializes (audit general item, step 3; fixed
// in step 4 — previously Initialize ran once and the dead session id
// was kept forever, leaving the gateway at 502 until it was manually
// restarted).
func (c *Client) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session = ""
	c.inited = false
}

// isSessionError reports whether an error looks like a dead MCP
// session (1MCP restarted, session id unknown server-side): an HTTP
// 404/410 from the endpoint, or a session error from the server. Only
// these trigger a reset + one retry; other errors (a tool returning
// isError, a file not found) are returned as-is so a write is never
// executed twice.
func isSessionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 404") ||
		strings.Contains(msg, "http 410") ||
		strings.Contains(msg, "session not found") ||
		strings.Contains(msg, "unknown session") ||
		strings.Contains(msg, "invalid session") ||
		strings.Contains(msg, "mcp-session") ||
		strings.Contains(msg, "actively refused") ||
		strings.Contains(msg, "connection refused")
}

// Initialize opens the MCP session (once). A failure here means 1MCP is
// down or unreachable; callers turn it into a 502. When the endpoint
// is still the placeholder, or connecting fails and rediscovery
// yields a different address, it retries once against the fresh
// address (Tailscale came up after MuseBridge started, or the
// tailnet name changed).
func (c *Client) Initialize(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inited {
		return nil
	}
	if isPlaceholderEndpoint(c.endpoint) {
		c.tryRediscoverLocked()
	}
	err := c.initializeLocked(ctx)
	if err != nil && c.tryRediscoverLocked() {
		err = c.initializeLocked(ctx)
	}
	return err
}

// initializeLocked performs one initialize handshake. Caller holds c.mu.
func (c *Client) initializeLocked(ctx context.Context) error {
	_, err := c.post(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "musebridge-gateway", "version": "0.3.0"},
	})
	if err != nil {
		return err
	}
	// Complete the handshake the way the working reference client does;
	// without it some servers never finish activating the session.
	if err := c.notify(ctx, "notifications/initialized"); err != nil {
		return err
	}
	c.inited = true
	return nil
}

// ToolsList returns the live tool list (used for the health probe and to
// confirm the files backend is alive: 77 tools, 16 files_*). A dead
// session after a 1MCP restart is reset and retried once.
func (c *Client) ToolsList(ctx context.Context) ([]ToolInfo, error) {
	if err := c.Initialize(ctx); err != nil {
		c.Reset()
		if err := c.Initialize(ctx); err != nil {
			return nil, err
		}
	}
	tools, err := c.toolsListOnce(ctx)
	if err != nil {
		c.Reset()
		if err := c.Initialize(ctx); err != nil {
			return nil, err
		}
		return c.toolsListOnce(ctx)
	}
	return tools, err
}

func (c *Client) toolsListOnce(ctx context.Context) ([]ToolInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.post(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []ToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(r.Result, &out); err != nil {
		return nil, fmt.Errorf("1MCP tools/list: bad result: %w", err)
	}
	return out.Tools, nil
}

// ToolInfo is the part of a tools/list entry the gateway needs.
type ToolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// SetGate installs a pre-call check (plugin market switches).
func (c *Client) SetGate(g func(name string) error) { c.gate = g }

// CallTool calls one 1MCP tool and returns the tool result text.
// isError in the result is returned as an error carrying the text.
// A dead session after a 1MCP restart is reset and retried once.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (string, error) {
	if c.gate != nil {
		if err := c.gate(name); err != nil {
			return "", err
		}
	}
	if err := c.Initialize(ctx); err != nil {
		return "", err
	}
	text, err := c.callToolOnce(ctx, name, args)
	if err != nil && isSessionError(err) {
		c.Reset()
		if err := c.Initialize(ctx); err != nil {
			return "", err
		}
		return c.callToolOnce(ctx, name, args)
	}
	return text, err
}

func (c *Client) callToolOnce(ctx context.Context, name string, args map[string]any) (string, error) {
	if isLowPriority(ctx) {
		// Yield the serialized client to interactive callers:
		// search issues thousands of calls back to back and would
		// otherwise keep re-taking the lock ahead of them.
		for c.waiters.Load() > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(25 * time.Millisecond):
			}
		}
	} else {
		c.waiters.Add(1)
		defer c.waiters.Add(-1)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.post(ctx, "tools/call", map[string]any{
		"name": name, "arguments": args,
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(r.Result, &out); err != nil {
		return "", fmt.Errorf("1MCP %s: bad result: %w", name, err)
	}
	var sb strings.Builder
	for _, part := range out.Content {
		sb.WriteString(part.Text)
	}
	text := sb.String()
	if out.IsError {
		return text, fmt.Errorf("1MCP %s: %s", name, truncate(text, 500))
	}
	return text, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
