package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Every API error must have the unified shape {"error","code"} so
// clients branch on code, never on message text.
func TestUnifiedErrorShape(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{http.StatusBadRequest, "bad_request"},
		{http.StatusUnauthorized, "unauthorized"},
		{http.StatusForbidden, "forbidden"},
		{http.StatusNotFound, "not_found"},
		{http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.StatusConflict, "conflict"},
		{http.StatusGone, "gone"},
		{http.StatusPreconditionFailed, "precondition_failed"},
		{http.StatusRequestEntityTooLarge, "payload_too_large"},
		{http.StatusTooManyRequests, "rate_limited"},
		{http.StatusInternalServerError, "internal_error"},
		{http.StatusBadGateway, "bad_gateway"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		writeAPIError(rec, c.status, "出错了")
		if rec.Code != c.status {
			t.Fatalf("status %d: got %d", c.status, rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("status %d: body not JSON: %v", c.status, err)
		}
		if body["error"] != "出错了" || body["code"] != c.code {
			t.Fatalf("status %d: shape %v, want error+code=%s", c.status, body, c.code)
		}
	}
}

// Handlers that build their own error map (with extra fields) get
// code injected by writeJSON without losing the extras.
func TestWriteJSONInjectsCode(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusConflict, map[string]any{
		"error":           "任务还在运行",
		"user_directives": []string{"先停下"},
	})
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "conflict" || body["user_directives"] == nil {
		t.Fatalf("extra fields or code lost: %v", body)
	}
	// Success payloads are untouched.
	rec = httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]any{"ok": true})
	body = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if _, has := body["code"]; has {
		t.Fatalf("success payload gained a code: %v", body)
	}
}
