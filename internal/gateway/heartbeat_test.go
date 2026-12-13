package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Sentinel heartbeat endpoint + false-alarm stats entry point.
func TestHeartbeatEndpointAndStats(t *testing.T) {
	s, tokID, plain := gateServer(t)
	task := s.act.StartTask(tokID, "p", "w", []string{"step"}, "doing", "why")
	handler := s.requireAuth(s.heartbeatHandler)
	body := `{"task_id":"` + task.ID + `","phase":"local-work","detail":"本地改了 2 个文件","files_changed":2}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/heartbeat", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+plain)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat: want 200 got %d %s", rec.Code, rec.Body.String())
	}
	got, _ := s.act.TaskByID(task.ID)
	if got.LastHeartbeatAt == nil || got.HeartbeatFiles != 2 {
		t.Fatalf("heartbeat not recorded: %+v", got)
	}
	// Wrong task id refused.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/heartbeat", strings.NewReader(`{"task_id":"t-nope","files_changed":1}`))
	req.Header.Set("Authorization", "Bearer "+plain)
	rec = httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown task: want 400 got %d", rec.Code)
	}
	// Stats entry point returns counters + rate.
	rec = httptest.NewRecorder()
	s.localStallStatsHandler(rec, httptest.NewRequest(http.MethodGet, "/local/v1/stall-stats", nil))
	var stats map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats["heartbeats"] != float64(1) {
		t.Fatalf("stats heartbeats=%v want 1", stats["heartbeats"])
	}
	if _, ok := stats["false_alarm_rate"]; !ok {
		t.Fatal("stats missing false_alarm_rate")
	}
}
