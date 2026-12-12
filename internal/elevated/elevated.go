package elevated

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

type Request struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	Name     string `json:"name"`
	Port     int    `json:"port,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Purpose  string `json:"purpose"`
	Status   string `json:"status"`
	Created  string `json:"created"`
	Result   string `json:"result,omitempty"`
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9 _.-]{1,64}$`)

func Validate(r Request) error {
	if !nameRe.MatchString(r.Name) {
		return fmt.Errorf("invalid name")
	}
	if r.Purpose == "" {
		return fmt.Errorf("purpose required")
	}
	switch r.Action {
	case "firewall-allow", "firewall-remove":
		if r.Port < 1 || r.Port > 65535 {
			return fmt.Errorf("invalid port")
		}
		if r.Protocol != "TCP" && r.Protocol != "UDP" {
			return fmt.Errorf("invalid protocol")
		}
	case "service-start", "service-stop", "service-restart":
	default:
		return fmt.Errorf("action not whitelisted")
	}
	return nil
}

// pendingTTL bounds how long a persisted pending request survives:
// created while the user is away, approved when back — but a stale
// privileged request must not wait forever.
const pendingTTL = 24 * time.Hour

type Store struct {
	mu    sync.Mutex
	items map[string]*Request
	order []string
	path  string // empty = in-memory only (tests)
}

func NewStore() *Store { return &Store{items: map[string]*Request{}} }

// NewStoreAt persists pending requests to dir/elevated.json so an app
// restart does not silently drop an approval card the user has not
// seen yet. On load only still-pending, unexpired, re-validated
// requests come back; approval still needs the user's click + UAC.
func NewStoreAt(dir string) *Store {
	s := NewStore()
	if dir == "" {
		return s
	}
	s.path = filepath.Join(dir, "elevated.json")
	data, err := os.ReadFile(s.path)
	if err != nil {
		return s
	}
	var saved []Request
	if json.Unmarshal(data, &saved) != nil {
		return s
	}
	for _, r := range saved {
		if r.Status != "pending" || Validate(r) != nil {
			continue
		}
		created, err := time.Parse(time.RFC3339, r.Created)
		if err != nil || time.Since(created) > pendingTTL {
			continue
		}
		cp := r
		s.items[r.ID] = &cp
		s.order = append(s.order, r.ID)
	}
	return s
}

// saveLocked writes pending requests atomically. Caller holds mu.
func (s *Store) saveLocked() {
	if s.path == "" {
		return
	}
	pending := []Request{}
	for _, id := range s.order {
		if s.items[id].Status == "pending" {
			pending = append(pending, *s.items[id])
		}
	}
	data, err := json.Marshal(pending)
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, data, 0600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}
func (s *Store) Create(r Request) (Request, error) {
	if e := Validate(r); e != nil {
		return r, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A failed rand must not mint a predictable/zero id, and a
	// collision must not silently replace a pending request.
	for {
		b := make([]byte, 6)
		if _, err := rand.Read(b); err != nil {
			return r, fmt.Errorf("generate request id: %w", err)
		}
		r.ID = "el_" + hex.EncodeToString(b)
		if _, exists := s.items[r.ID]; !exists {
			break
		}
	}
	r.Status = "pending"
	r.Created = time.Now().Format(time.RFC3339)
	cp := r
	s.items[r.ID] = &cp
	s.order = append(s.order, r.ID)
	s.saveLocked()
	return r, nil
}

// expireLocked marks pending requests older than pendingTTL as
// expired. The TTL used to apply only when reloading from disk,
// so a request created in a long-running process stayed
// approvable forever. Caller holds mu.
func (s *Store) expireLocked() {
	changed := false
	for _, r := range s.items {
		if r.Status != "pending" {
			continue
		}
		created, err := time.Parse(time.RFC3339, r.Created)
		if err != nil || time.Since(created) > pendingTTL {
			r.Status = "expired"
			changed = true
		}
	}
	if changed {
		s.saveLocked()
	}
}

func (s *Store) List() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	out := []Request{}
	for _, id := range s.order {
		out = append(out, *s.items[id])
	}
	return out
}
func (s *Store) Decide(id string, approve bool) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	r, ok := s.items[id]
	if !ok {
		return Request{}, fmt.Errorf("not found")
	}
	if r.Status == "expired" {
		return *r, fmt.Errorf("expired: pending longer than %s, ask again", pendingTTL)
	}
	if r.Status != "pending" {
		return *r, fmt.Errorf("already decided")
	}
	if approve {
		r.Status = "approved"
	} else {
		r.Status = "rejected"
	}
	s.saveLocked()
	return *r, nil
}
func (s *Store) Finish(id, result string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, exists := s.items[id]; exists {
		r.Result = result
		if ok {
			r.Status = "done"
		} else {
			r.Status = "failed"
		}
	}
}
