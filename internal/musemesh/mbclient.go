package musemesh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// MBClient talks to the MuseBridge gateway API. Endpoint shapes mirror
// internal/gateway in this repository:
//
//	GET  /api/v1/health            -> {ok, version}
//	POST /api/v1/pairing/exchange  {code,name,avatar,device} blocks
//	                               until the user approves/rejects in
//	                               MB (110s server timeout, 408 = retry
//	                               with same code); returns NO
//	                               credential by design.
//	POST /api/v1/report            Bearer auth; plan/narrative report,
//	                               returns task_id when starting.
//	POST /api/v1/heartbeat         Bearer auth; {task_id, phase,
//	                               detail, files_changed}
type MBClient struct {
	BaseURL string
	Token   func() string // current access key; may return "" pre-onboard
	HTTP    *http.Client
}

func NewMBClient(baseURL string, token func() string) *MBClient {
	return &MBClient{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// APIError is a non-2xx MuseBridge response. Code is the stable
// machine-readable field; branch on it, never on Message.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("musebridge http %d (%s): %s", e.Status, e.Code, e.Message)
}

func (c *MBClient) do(ctx context.Context, method, path string, body any, auth bool) (map[string]any, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		tok := ""
		if c.Token != nil {
			tok = c.Token()
		}
		if tok == "" {
			return nil, fmt.Errorf("no access key stored yet: finish onboarding first")
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := out["error"].(string)
		code, _ := out["code"].(string)
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		return out, &APIError{Status: resp.StatusCode, Code: code, Message: msg}
	}
	return out, nil
}

// Health checks gateway reachability (no auth, no secrets exposed).
func (c *MBClient) Health(ctx context.Context) (map[string]any, error) {
	return c.do(ctx, http.MethodGet, "/api/v1/health", nil, false)
}

// KnockResult is a successful pairing exchange. Note the absence of
// any credential: the user copies the access key from the MB account
// row into the secure dialog, and the node stores it via IdentityStore.
type KnockResult struct {
	Approved       bool
	Gateway        string
	NetworkEnabled bool
	Next           string
}

// Knock performs one pairing exchange attempt. The server blocks up to
// ~110s waiting for the user to approve, so the HTTP client timeout is
// raised for this call. A 408 APIError means "still waiting, retry
// with the same code" — see KnockWait.
func (c *MBClient) Knock(ctx context.Context, code, name, device string) (KnockResult, error) {
	clone := *c
	clone.HTTP = &http.Client{Timeout: 130 * time.Second}
	out, err := clone.do(ctx, http.MethodPost, "/api/v1/pairing/exchange", map[string]any{
		"code": code, "name": name, "device": device,
	}, false)
	if err != nil {
		return KnockResult{}, err
	}
	res := KnockResult{}
	res.Approved, _ = out["approved"].(bool)
	res.Gateway, _ = out["gateway"].(string)
	res.NetworkEnabled, _ = out["network_enabled"].(bool)
	res.Next, _ = out["next"].(string)
	return res, nil
}

// KnockWait retries Knock on 408 (user has not decided yet) until
// approval, rejection, or ctx ends. Invite codes expire server-side
// (30 min), so callers should bound ctx accordingly.
func (c *MBClient) KnockWait(ctx context.Context, code, name, device string) (KnockResult, error) {
	for {
		res, err := c.Knock(ctx, code, name, device)
		if err == nil {
			return res, nil
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusRequestTimeout {
			select {
			case <-ctx.Done():
				return KnockResult{}, ctx.Err()
			case <-time.After(2 * time.Second):
				continue
			}
		}
		return KnockResult{}, err
	}
}

// Report forwards a plan/narrative report. The payload is passed
// through as-is so the node never lags MB's report schema; MB
// validates (Chinese text required, doing/narrative required).
func (c *MBClient) Report(ctx context.Context, payload map[string]any) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, "/api/v1/report", payload, true)
}

// Heartbeat sends a sentinel/keepalive heartbeat for a task.
// filesChanged must reflect real observed changes; a bare timer tick
// uses phase "alive" with filesChanged 0 and does not count as
// progress on the MB side.
func (c *MBClient) Heartbeat(ctx context.Context, taskID, phase, detail string, filesChanged int) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, "/api/v1/heartbeat", map[string]any{
		"task_id": taskID, "phase": phase, "detail": detail, "files_changed": filesChanged,
	}, true)
}

// NodeStatus posts this node's registry status to MuseBridge
// (POST /api/v1/node/status, Bearer auth). The node console page
// merges it with the account list; stale nodes show offline.
func (c *MBClient) NodeStatus(ctx context.Context, payload map[string]any) error {
	_, err := c.do(ctx, http.MethodPost, "/api/v1/node/status", payload, true)
	return err
}

// Verify checks the stored access key against an authenticated
// endpoint (GET /api/v1/roots). "Key stored" must never be reported
// as "onboarded" without this: a wrong/revoked key fails here.
func (c *MBClient) Verify(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/api/v1/roots", nil, true)
	return err
}
