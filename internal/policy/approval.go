package policy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// approval.go: scoped grants + payload-bound approvals (items 2/6).
//
// Root gap: approvals used to be a bare yes/no on a queued job. The
// thing approved and the thing later executed were linked only by
// an id, a rejection carried no reason back to the agent, and the
// same approval could in principle be presented twice. Here every
// approval is bound to the SHA-256 of the canonical payload: the
// executor re-hashes what it is about to run and Consume refuses
// any mismatch, any replay (already consumed), and any expired
// approval. Reject requires storing the user's reason so it rides
// back to the agent and into the audit log.
//
// Grants are the scoped middle ground between "ask every time" and
// "allow forever": session (token+task), directory, and TTL bounds,
// matched on tool + rule class. A grant never covers deny rules and
// never covers a different directory or task.

const ApprovalTTL = 10 * time.Minute

// PayloadHash hashes the canonical form of a request. Field order
// is fixed by the struct; args order matters (it is the command).
func PayloadHash(req Request) string {
	canon := struct {
		Tool, Command, Program, Target, Dir, TokenID, TaskID, NodeID string
		Args                                                         []string
		CrossNode, OutOfScope                                        bool
	}{req.Tool, req.Command, req.Program, req.Target, req.Dir, req.TokenID, req.TaskID, req.NodeID, req.Args, req.CrossNode, req.OutOfScope}
	data, _ := json.Marshal(canon)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Approval is one pending/decided ask-tier request.
type Approval struct {
	ID          string     `json:"id"`
	PayloadHash string     `json:"payload_hash"`
	Request     Request    `json:"request"`
	Decision    Decision   `json:"decision"`
	FullText    string     `json:"full_text"` // complete, never truncated
	Status      string     `json:"status"`    // pending|approved|rejected|consumed|expired
	Reason      string     `json:"reason,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
}

// Grant is a scoped, expiring allowance for ask-tier repeats.
type Grant struct {
	ID      string `json:"id"`
	TokenID string `json:"token_id"`
	TaskID  string `json:"task_id,omitempty"` // empty = any task of this token (session scope is token+task; dir scope sets Dir)
	Dir     string `json:"dir,omitempty"`
	Tool    string `json:"tool"`
	Rule    string `json:"rule"`
	// Program: first command word the grant was minted for; a
	// grant for `git push` must not cover `curl` under the same
	// rule class.
	Program   string    `json:"program,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Stats counts policy outcomes for the false-alarm / approval-rate
// panel (item 5). In-memory since process start; the audit log is
// the durable record.
type Stats struct {
	Allowed  int `json:"allowed"`
	Asked    int `json:"asked"`
	Denied   int `json:"denied"`
	Granted  int `json:"granted"` // ask covered by scoped grant
	Approved int `json:"approved"`
	Rejected int `json:"rejected"`
	Consumed int `json:"consumed"`
	Replayed int `json:"replayed"` // consume attempts refused (replay/hash/expiry)
}

// Manager holds approvals + grants. Safe for concurrent use.
type Manager struct {
	mu        sync.Mutex
	approvals map[string]*Approval
	grants    []Grant
	stats     Stats
	now       func() time.Time
}

func NewManager() *Manager {
	return &Manager{approvals: map[string]*Approval{}, now: time.Now}
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// RecordAllow/RecordDeny feed the stats panel.
func (m *Manager) RecordAllow() { m.mu.Lock(); m.stats.Allowed++; m.mu.Unlock() }
func (m *Manager) RecordDeny()  { m.mu.Lock(); m.stats.Denied++; m.mu.Unlock() }

// CheckGrant reports whether a live scoped grant covers this
// ask-tier request. Deny is never grantable (caller checks verdict).
func (m *Manager) CheckGrant(req Request, dec Decision) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	kept := m.grants[:0]
	hit := false
	for _, g := range m.grants {
		if now.After(g.ExpiresAt) {
			continue
		}
		kept = append(kept, g)
		if g.TokenID != req.TokenID || g.Tool != req.Tool || g.Rule != dec.Rule {
			continue
		}
		if g.TaskID != "" && g.TaskID != req.TaskID {
			continue
		}
		if g.Program != "" && g.Program != programWord(req) {
			continue
		}
		if g.Dir != "" && !dirWithin(req.Dir, g.Dir) && !dirWithin(req.Target, g.Dir) {
			continue
		}
		hit = true
	}
	m.grants = kept
	if hit {
		m.stats.Granted++
	}
	return hit
}

func programWord(req Request) string {
	text := strings.TrimSpace(req.FullText())
	if i := strings.IndexAny(text, " \t"); i > 0 {
		text = text[:i]
	}
	return strings.ToLower(text)
}

func dirWithin(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	d := strings.ToLower(strings.ReplaceAll(dir, "\\", "/"))
	d = strings.TrimSuffix(d, "/")
	return p == d || strings.HasPrefix(p, d+"/")
}

// AddGrant stores a grant chosen on the approval card. ttl<=0 means
// the default session length (2h); ttl is capped at 24h.
func (m *Manager) AddGrant(g Grant, ttl time.Duration) Grant {
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	if ttl > 24*time.Hour {
		ttl = 24 * time.Hour
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	g.ID = newID("grant_")
	g.CreatedAt = m.now()
	g.ExpiresAt = g.CreatedAt.Add(ttl)
	m.grants = append(m.grants, g)
	return g
}

// Grants lists live grants (for the settings/approval UI).
func (m *Manager) Grants() []Grant {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	out := []Grant{}
	for _, g := range m.grants {
		if now.Before(g.ExpiresAt) {
			out = append(out, g)
		}
	}
	return out
}

// RevokeGrant removes one grant by id.
func (m *Manager) RevokeGrant(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, g := range m.grants {
		if g.ID == id {
			m.grants = append(m.grants[:i], m.grants[i+1:]...)
			return true
		}
	}
	return false
}

// RequestApproval parks an ask-tier request for the user. The same
// payload re-requested while pending returns the existing approval
// instead of stacking duplicates.
func (m *Manager) RequestApproval(req Request, dec Decision) *Approval {
	hash := PayloadHash(req)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for _, a := range m.approvals {
		if a.PayloadHash == hash && a.Status == "pending" && now.Before(a.ExpiresAt) {
			cp := *a
			return &cp
		}
	}
	a := &Approval{
		ID: newID("appr_"), PayloadHash: hash, Request: req, Decision: dec,
		FullText: req.FullText(), Status: "pending",
		CreatedAt: now, ExpiresAt: now.Add(ApprovalTTL),
	}
	m.approvals[a.ID] = a
	m.stats.Asked++
	cp := *a
	return &cp
}

// Pending lists approvals still waiting (expired ones are flipped
// to expired and excluded).
func (m *Manager) Pending() []Approval {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	out := []Approval{}
	for _, a := range m.approvals {
		if a.Status == "pending" && now.After(a.ExpiresAt) {
			a.Status = "expired"
		}
		if a.Status == "pending" {
			out = append(out, *a)
		}
	}
	return out
}

// Get returns one approval by id.
func (m *Manager) Get(id string) (Approval, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[id]
	if !ok {
		return Approval{}, false
	}
	if a.Status == "pending" && m.now().After(a.ExpiresAt) {
		a.Status = "expired"
	}
	return *a, true
}

// Decide records the user's verdict. Reject carries the reason back
// to the agent; deciding an expired or already-decided approval is
// refused (no silent re-decision).
func (m *Manager) Decide(id string, approve bool, reason string) (Approval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[id]
	if !ok {
		return Approval{}, fmt.Errorf("approval not found")
	}
	if a.Status == "pending" && m.now().After(a.ExpiresAt) {
		a.Status = "expired"
	}
	if a.Status != "pending" {
		return *a, fmt.Errorf("approval is %s, cannot decide again", a.Status)
	}
	now := m.now()
	a.DecidedAt = &now
	a.Reason = strings.TrimSpace(reason)
	if approve {
		a.Status = "approved"
		// The execution window restarts at approval: the agent may
		// have waited most of the TTL for the user.
		a.ExpiresAt = now.Add(ApprovalTTL)
		m.stats.Approved++
	} else {
		a.Status = "rejected"
		m.stats.Rejected++
	}
	return *a, nil
}

// Consume verifies, immediately before execution, that this exact
// payload was approved, is unexpired, and has never been consumed.
// Any mismatch is a hard refusal and counted as a replay attempt.
func (m *Manager) Consume(id string, req Request) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[id]
	if !ok {
		m.stats.Replayed++
		return fmt.Errorf("approval %s not found", id)
	}
	if a.Status == "approved" && m.now().After(a.ExpiresAt) {
		a.Status = "expired"
	}
	switch {
	case a.Status == "consumed":
		m.stats.Replayed++
		return fmt.Errorf("approval already used once; ask again for a new one")
	case a.Status == "expired":
		m.stats.Replayed++
		return fmt.Errorf("approval expired; ask again")
	case a.Status == "rejected":
		m.stats.Replayed++
		return fmt.Errorf("user rejected this: %s", a.Reason)
	case a.Status != "approved":
		return fmt.Errorf("approval is still pending user decision")
	case a.PayloadHash != PayloadHash(req):
		m.stats.Replayed++
		return fmt.Errorf("payload changed since approval (hash mismatch); ask again for the new payload")
	}
	a.Status = "consumed"
	m.stats.Consumed++
	return nil
}

// Stats returns the counters.
func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}
