package elevated

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
	// Diagnose-only enum parameters (action=diagnose). Every
	// field is whitelist-validated; irrelevant fields must stay
	// empty so nothing can be smuggled past the approval card.
	DiagKind  string `json:"diag_kind,omitempty"`
	Drive     string `json:"drive,omitempty"`
	Log       string `json:"log,omitempty"`
	Count     int    `json:"count,omitempty"`
	Level     string `json:"level,omitempty"`
	State     string `json:"state,omitempty"`
	Key       string `json:"key,omitempty"`
	Requester string `json:"requester,omitempty"` // token id, audit + result ownership
	Status    string `json:"status"`
	Created   string `json:"created"`
	Result   string `json:"result,omitempty"`
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9 _.-]{1,64}$`)

func Validate(r Request) error { return validate(r, true) }

// validate checks the whitelisted action fields. Purpose is only
// required when a request is created (the user reads it before
// approving); the elevated helper never sees it.
func validate(r Request, needPurpose bool) error {
	if needPurpose && r.Purpose == "" {
		return fmt.Errorf("purpose required")
	}
	if r.Action == "diagnose" {
		return validateDiagnose(r)
	}
	if !nameRe.MatchString(r.Name) {
		return fmt.Errorf("invalid name")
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

// Args encodes an approved request for the elevated helper's
// command line. The request used to travel through a predictable
// temp file (mb-elev-<id>.json in the shared temp dir): between
// the user's approval click and the UAC prompt being answered,
// any same-user process could swap the file's contents, so the
// helper would run a different whitelisted action than the one
// approved. Arguments are fixed at process creation and cannot
// be swapped while UAC waits.
func Args(r Request) []string {
	// PowerShell drops empty-string arguments to native exes, so
	// an empty protocol (service actions) travels as "-".
	protocol := r.Protocol
	if protocol == "" {
		protocol = "-"
	}
	return []string{r.Action, r.Name, strconv.Itoa(r.Port), protocol}
}

// ParseArgs is the helper side of Args; it re-validates every
// field, so a hand-crafted command line gets no more than the
// whitelist allows.
func ParseArgs(args []string) (Request, error) {
	if len(args) != 4 {
		return Request{}, fmt.Errorf("usage: elevated-helper <action> <name> <port> <protocol>")
	}
	port, err := strconv.Atoi(args[2])
	if err != nil {
		return Request{}, fmt.Errorf("invalid port")
	}
	protocol := args[3]
	if protocol == "-" {
		protocol = ""
	}
	r := Request{Action: args[0], Name: args[1], Port: port, Protocol: protocol}
	if err := validate(r, false); err != nil {
		return Request{}, err
	}
	return r, nil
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
func (s *Store) Get(id string) (Request, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	r, ok := s.items[id]
	if !ok {
		return Request{}, false
	}
	return *r, true
}

func (s *Store) Create(r Request) (Request, error) {
	if len([]rune(r.Purpose)) > 500 {
		return r, fmt.Errorf("purpose too long")
	}
	r.ID, r.Status, r.Result, r.Created = "", "", "", ""
	if r.Action == "diagnose" {
		r.Name = r.DiagKind
	}
	if e := Validate(r); e != nil {
		return r, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	pending := 0
	for _, it := range s.items {
		if it.Status == "pending" {
			pending++
		}
	}
	if pending >= 5 {
		return r, fmt.Errorf("too many pending elevated requests; decide the existing cards first")
	}
	// Prune finished history so results cannot grow unbounded.
	for len(s.order) > 50 {
		oldest := s.order[0]
		if s.items[oldest].Status == "pending" {
			break
		}
		delete(s.items, oldest)
		s.order = s.order[1:]
	}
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
