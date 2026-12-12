package elevated

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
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

type Store struct {
	mu    sync.Mutex
	items map[string]*Request
	order []string
}

func NewStore() *Store { return &Store{items: map[string]*Request{}} }
func (s *Store) Create(r Request) (Request, error) {
	if e := Validate(r); e != nil {
		return r, e
	}
	b := make([]byte, 6)
	rand.Read(b)
	r.ID = "el_" + hex.EncodeToString(b)
	r.Status = "pending"
	r.Created = time.Now().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := r
	s.items[r.ID] = &cp
	s.order = append(s.order, r.ID)
	return r, nil
}
func (s *Store) List() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Request{}
	for _, id := range s.order {
		out = append(out, *s.items[id])
	}
	return out
}
func (s *Store) Decide(id string, approve bool) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.items[id]
	if !ok {
		return Request{}, fmt.Errorf("not found")
	}
	if r.Status != "pending" {
		return *r, fmt.Errorf("already decided")
	}
	if approve {
		r.Status = "approved"
	} else {
		r.Status = "rejected"
	}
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
