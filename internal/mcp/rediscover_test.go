package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeMCPServer answers initialize and notifications/initialized the
// way 1MCP does, so Initialize can complete against it.
func fakeMCPServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("mcp-session-id", "test-session")
		if req.ID == nil { // notification
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      *req.ID,
			"result":  map[string]any{},
		})
	}))
}

// Starting on the placeholder (Tailscale not up yet at app start)
// must recover via rediscovery on the first connect, with no restart.
func TestInitializeRediscoveryFromPlaceholder(t *testing.T) {
	srv := fakeMCPServer(t)
	defer srv.Close()

	c := NewClient("https://<tailscale-host>:9443/mcp")
	c.SetRediscover(func() string { return srv.URL })
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize after rediscovery: %v", err)
	}
	if c.Endpoint() != srv.URL {
		t.Fatalf("endpoint = %q, want %q", c.Endpoint(), srv.URL)
	}
}

// A stale endpoint that fails to connect must retry once against a
// freshly discovered, different address.
func TestInitializeRediscoveryAfterFailure(t *testing.T) {
	srv := fakeMCPServer(t)
	defer srv.Close()

	c := NewClient("http://127.0.0.1:1/mcp") // nothing listens here
	c.SetRediscover(func() string { return srv.URL })
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize after rediscovery retry: %v", err)
	}
	if c.Endpoint() != srv.URL {
		t.Fatalf("endpoint = %q, want %q", c.Endpoint(), srv.URL)
	}
}

// Rediscovery returning the same or an empty address must not loop
// or mask the original failure.
func TestInitializeRediscoveryNoChange(t *testing.T) {
	c := NewClient("http://127.0.0.1:1/mcp")
	c.SetRediscover(func() string { return "" })
	if err := c.Initialize(context.Background()); err == nil {
		t.Fatal("Initialize should fail when rediscovery finds nothing")
	}
	if c.Endpoint() != "http://127.0.0.1:1/mcp" {
		t.Fatalf("endpoint changed unexpectedly: %q", c.Endpoint())
	}
}
