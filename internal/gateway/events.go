package gateway

import (
	"fmt"
	"net/http"
	"time"
)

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
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel := s.act.Subscribe()
	defer cancel()
	if _, err := fmt.Fprintf(w, "event: version\ndata: %d\n\n", s.act.Version()); err != nil {
		return
	}
	fl.Flush()
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case v := <-ch:
			if _, err := fmt.Fprintf(w, "event: version\ndata: %d\n\n", v); err != nil {
				return
			}
			fl.Flush()
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}
