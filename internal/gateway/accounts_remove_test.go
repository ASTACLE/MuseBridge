package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Regression: the Accounts page removes an account with
// POST /local/v1/accounts/{id}/remove (postJson, like disable/enable),
// but tokensRevokeHandler only accepted DELETE, so every removal from
// the UI failed with 405 "method not allowed". The handler must accept
// the UI's POST (DELETE stays valid for the tokens route) while the
// local-route guard and other methods stay exactly as strict.
func TestAccountRemoveAcceptsUIPost(t *testing.T) {
	s, aID, _, bID, _ := meshServer(t)
	s.session = "test-session-token-0123456789abcdef"
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	h := s.securityGuard(mux)

	call := func(method, path string, withSession bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = "127.0.0.1:5000"
		req.Host = "127.0.0.1:18080"
		if withSession {
			req.Header.Set("X-MB-Session", s.session)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	exists := func(id string) bool {
		tok, err := s.tokens.Get(id)
		return err == nil && tok != nil
	}

	// Local auth is unchanged: no session token, no removal.
	if rec := call(http.MethodPost, "/local/v1/accounts/"+aID+"/remove", false); rec.Code != http.StatusForbidden {
		t.Fatalf("remove without session: got %d want 403: %s", rec.Code, rec.Body.String())
	}
	if !exists(aID) {
		t.Fatal("account removed without session token")
	}

	// Other methods stay refused and must not remove anything.
	if rec := call(http.MethodGet, "/local/v1/accounts/"+aID+"/remove", true); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET remove: got %d want 405: %s", rec.Code, rec.Body.String())
	}
	if !exists(aID) {
		t.Fatal("account removed by GET")
	}

	// The exact call the Accounts page makes.
	if rec := call(http.MethodPost, "/local/v1/accounts/"+aID+"/remove", true); rec.Code != http.StatusOK {
		t.Fatalf("POST remove (UI call): got %d want 200: %s", rec.Code, rec.Body.String())
	}
	if exists(aID) {
		t.Fatal("account still exists after POST remove")
	}

	// The pre-existing DELETE contract on the tokens route keeps working.
	if rec := call(http.MethodDelete, "/local/v1/tokens/"+bID+"/revoke", true); rec.Code != http.StatusOK {
		t.Fatalf("DELETE revoke: got %d want 200: %s", rec.Code, rec.Body.String())
	}
	if exists(bID) {
		t.Fatal("token still exists after DELETE revoke")
	}
}
