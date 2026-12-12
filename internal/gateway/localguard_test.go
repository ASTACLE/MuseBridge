package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalGuardLoopbackOnly(t *testing.T) {
	h := localGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	cases := []struct {
		path, remote string
		want         int
	}{
		{"/local/v1/tokens", "127.0.0.1:5000", 200},
		{"/local/v1/tokens", "10.0.0.3:5000", 403},
		{"/api/v1/health", "10.0.0.3:5000", 200},
		{"/api/v1/roots", "10.0.0.3:5000", 200},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.path, nil)
		req.RemoteAddr = c.remote
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s from %s = %d want %d", c.path, c.remote, rec.Code, c.want)
		}
	}
}
