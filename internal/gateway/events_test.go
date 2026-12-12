package gateway

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/exec"
	"github.com/ASTACLE/MuseBridge/internal/files"
	"github.com/ASTACLE/MuseBridge/internal/mcp"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

func TestEventsStreamPushesVersion(t *testing.T) {
	dir := t.TempDir()
	roots := files.DefaultRoots()
	act := activity.NewStore(dir)
	srv := NewServer(
		config.Config{Addr: "127.0.0.1:0", DataDir: dir},
		mcp.NewClient("http://127.0.0.1:1/mcp"), roots, files.NewGuard(roots, ""),
		token.NewStore(filepath.Join(dir, "tokens.json")), act, exec.NewJobStore(), nil,
		exec.NewRunner("", nil, nil),
	)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/local/v1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content type %q", ct)
	}
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	// Initial version, then a mutation must push a new one.
	act.SetReport(activity.Report{TokenID: "t1", Project: "p", Doing: "d"})
	seen := 0
	for seen < 2 {
		select {
		case l := <-lines:
			if strings.HasPrefix(l, "data: ") {
				seen++
			}
		case <-ctx.Done():
			t.Fatalf("only %d version events", seen)
		}
	}
}
