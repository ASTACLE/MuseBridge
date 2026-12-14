package gateway

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

// P0 regression: unauthenticated failures must not write one
// audit line per request. The limiter audits the first few per
// window and aggregates the rest, so audit volume is bounded
// regardless of request rate.
func TestUnauthLimiterAggregatesAudit(t *testing.T) {
	var l unauthLimiter
	now := time.Now()
	audited, aggregated := 0, 0
	for i := 0; i < 5000; i++ {
		d := l.recordFailure(now)
		if d.audit {
			audited++
		}
		aggregated += d.suppressed
		if i < unauthLimitPerMinute && d.exceeded {
			t.Fatalf("failure %d: exceeded too early", i)
		}
		if i >= unauthLimitPerMinute && !d.exceeded {
			t.Fatalf("failure %d: want exceeded (429)", i)
		}
	}
	if audited != unauthAuditPerMinute {
		t.Fatalf("audited %d individual failures, want %d", audited, unauthAuditPerMinute)
	}
	// 4990 suppressed: 4 aggregate lines of 1000 emitted in-window,
	// remainder flushed on window rollover.
	if aggregated != 4000 {
		t.Fatalf("in-window aggregated %d, want 4000", aggregated)
	}
	d := l.recordFailure(now.Add(61 * time.Second))
	if d.suppressed != 990 {
		t.Fatalf("rollover flush %d, want 990", d.suppressed)
	}
	if !d.audit || d.exceeded {
		t.Fatalf("new window must audit again and not be exceeded: %+v", d)
	}
}

// P0 regression, end to end through requireScope (which had no
// limiter at all): 3000 unauthenticated requests produce a
// bounded number of audit lines, 401s turn into 429s past the
// limit, and a valid token still works afterwards.
func TestUnauthFloodBoundedAuditLines(t *testing.T) {
	s, _, plain := gateServer(t)
	aud, err := audit.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer aud.Close()
	s.audit = aud
	handler := s.requireScope(token.OpExec, func(w http.ResponseWriter, r *http.Request, tok *token.Token) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	codes := map[int]int{}
	for i := 0; i < 3000; i++ {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, "/api/v1/exec/job1", nil))
		codes[rec.Code]++
	}
	if codes[http.StatusUnauthorized] != unauthLimitPerMinute || codes[http.StatusTooManyRequests] != 2000 {
		t.Fatalf("codes %v, want %d x 401 + 2000 x 429", codes, unauthLimitPerMinute)
	}
	entries, err := aud.Tail(1000)
	if err != nil {
		t.Fatal(err)
	}
	fails, aggregates := 0, 0
	for _, e := range entries {
		if e.Op != audit.OpTokenAuthFail {
			continue
		}
		if strings.HasPrefix(e.Detail, "aggregated ") {
			aggregates++
		} else {
			fails++
		}
	}
	// 10 individual + 2 aggregates (2990 suppressed), not 3000.
	if fails != unauthAuditPerMinute || aggregates != 2 {
		t.Fatalf("audit lines: %d individual + %d aggregate, want %d + 2", fails, aggregates, unauthAuditPerMinute)
	}
	// Valid token unaffected by the flood.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/exec/job1", nil)
	req.Header.Set("Authorization", "Bearer "+plain)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token after flood: %d %s", rec.Code, rec.Body.String())
	}
}

// P0 regression: ordinary requests keep short read/write
// deadlines, but authenticated mesh transfer and the SSE stream
// outlive them. Deadlines are shrunk so the separation is
// observable in milliseconds.
func TestDeadlineSeparation(t *testing.T) {
	oldRead, oldWrite, oldTransfer, oldSSE := ordinaryReadTimeout, ordinaryWriteTimeout, transferTimeout, sseWriteTimeout
	ordinaryReadTimeout = 300 * time.Millisecond
	ordinaryWriteTimeout = 300 * time.Millisecond
	transferTimeout = 10 * time.Second
	sseWriteTimeout = 2 * time.Second
	defer func() {
		ordinaryReadTimeout, ordinaryWriteTimeout = oldRead, oldWrite
		transferTimeout, sseWriteTimeout = oldTransfer, oldSSE
	}()

	s, _, plain := gateServer(t)
	mux := http.NewServeMux()
	slowWrite := func(w http.ResponseWriter, r *http.Request, tok *token.Token) {
		time.Sleep(900 * time.Millisecond)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
	mux.HandleFunc("/api/v1/roots", s.requireAuth(slowWrite))
	mux.HandleFunc("/api/v1/mesh/files/{id}", s.requireAuth(slowWrite))
	mux.HandleFunc("/api/v1/mesh/send-file", s.requireAuth(func(w http.ResponseWriter, r *http.Request, tok *token.Token) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"bytes": len(body)})
	}))
	mux.HandleFunc("/local/v1/events", s.localEventsHandler)
	ts := httptest.NewServer(s.deadlineGuard(mux))
	defer ts.Close()

	get := func(path string) (int, error) {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
		return resp.StatusCode, err
	}

	// Ordinary slow write dies on the ordinary write deadline.
	if code, err := get("/api/v1/roots"); err == nil && code == http.StatusOK {
		t.Fatal("ordinary slow request must hit the write deadline")
	}
	// Authenticated download slow write survives on the transfer
	// deadline.
	if code, err := get("/api/v1/mesh/files/job1"); err != nil || code != http.StatusOK {
		t.Fatalf("transfer download: code=%d err=%v", code, err)
	}

	// Authenticated upload trickling past the ordinary read
	// deadline survives on the transfer deadline.
	pr, pw := io.Pipe()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/mesh/send-file?to=x&name=f&sha256=abc", pr)
	req.Header.Set("Authorization", "Bearer "+plain)
	go func() {
		_, _ = pw.Write([]byte("hello "))
		time.Sleep(700 * time.Millisecond) // > ordinary read deadline
		_, _ = pw.Write([]byte("world"))
		_ = pw.Close()
	}()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("transfer upload: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"bytes":11`) {
		t.Fatalf("transfer upload: %d %s", resp.StatusCode, body)
	}

	// SSE stream stays open past the ordinary deadlines and
	// still pushes.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ereq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/local/v1/events", nil)
	eresp, err := http.DefaultClient.Do(ereq)
	if err != nil {
		t.Fatal(err)
	}
	defer eresp.Body.Close()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(eresp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	readData := func() string {
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatal("SSE stream closed early")
				}
				if strings.HasPrefix(l, "data: ") {
					return l
				}
			case <-ctx.Done():
				t.Fatal("timed out waiting for SSE data")
			}
		}
	}
	readData() // initial version
	time.Sleep(700 * time.Millisecond)
	s.act.SetReport(activity.Report{TokenID: "t1", Project: "p", Doing: "d"})
	readData() // pushed after ordinary deadlines would have fired
}
