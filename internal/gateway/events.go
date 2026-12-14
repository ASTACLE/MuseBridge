package gateway

import (
	"fmt"
	"net/http"
	"time"
)

// sseWriteTimeout bounds one SSE write (event or heartbeat). The
// stream itself is indefinite: the write deadline is renewed
// before every write instead of being one global WriteTimeout
// that dropped the stream after 120s. A var so tests can shrink
// it. Must stay comfortably above the 25s heartbeat interval.
var sseWriteTimeout = 60 * time.Second

// localEventsHandler streams activity version bumps as SSE so the
// UI refreshes on push instead of polling every 2s. The payload is
// just the version; the UI refetches /local/v1/activity (one source
// of truth for the snapshot shape). Heartbeat comments keep
// proxies from idling the connection out. Auth is the usual
// /local/ guard (loopback + Origin + session header); the frontend
// reads it with fetch streaming because EventSource cannot set
// the session header.
func (s *Server) localEventsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	rc := http.NewResponseController(w)
	// The ordinary read deadline must not kill a stream that
	// never reads a body: clear it. Client disconnect is still
	// detected via the request context and failed heartbeat
	// writes. The write deadline is renewed per write below, so
	// a stuck client is bounded by sseWriteTimeout, not forever.
	_ = rc.SetReadDeadline(time.Time{})
	write := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		if _, err := fmt.Fprint(w, text); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.act.Subscribe()
	defer cancel()
	if !write(fmt.Sprintf("event: version\ndata: %d\n\n", s.act.Version())) {
		return
	}
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case v := <-ch:
			if !write(fmt.Sprintf("event: version\ndata: %d\n\n", v)) {
				return
			}
		case <-beat.C:
			if !write(": heartbeat\n\n") {
				return
			}
		}
	}
}
