package policy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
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
	// Auto-review (scheme 1): queued = waiting for an independent
	// review process; rejected = reviewer said no/unsure, card is
	// back with the user (still pending, not a final rejection).
	ReviewState  string `json:"review_state,omitempty"`
	ReviewReason string `json:"review_reason,omitempty"`
	ReviewerID   string `json:"reviewer_id,omitempty"`
}

// AutoReviewRecord is one auto-approve outcome for the dashboard
// list (who approved what, why) — the audit log stays durable.
type AutoReviewRecord struct {
	ApprovalID string    `json:"approval_id,omitempty"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`    // safe | reviewer
	Verdict    string    `json:"verdict"` // approved | rejected
	Reason     string    `json:"reason"`
	ReviewerID string    `json:"reviewer_id,omitempty"`
	Rule       string    `json:"rule,omitempty"`
	TaskID     string    `json:"task_id,omitempty"`
	FullText   string    `json:"full_text"`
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
	// Auto-review counters (scheme 1).
	AutoApproved     int  `json:"auto_approved"`   // rule-table safe, direct
	ReviewApproved   int  `json:"review_approved"` // independent reviewer yes
	ReviewRejected   int  `json:"review_rejected"` // reviewer no/unsure -> user
	AutoReviewPaused bool `json:"auto_review_paused"`
	// Fast-screen counters (2026-12-14): every screen verdict,
	// full-access releases, review queue entries, breaker trips.
	ScreenSafe   int            `json:"screen_safe"`
	ScreenGrey   int            `json:"screen_grey"`
	ScreenNever  int            `json:"screen_never"`
	ScreenByCode map[string]int `json:"screen_by_code,omitempty"`
	FullApproved int            `json:"full_approved"`
	ReviewQueued int            `json:"review_queued"`
	BreakerTrips int            `json:"breaker_trips"`
}

// Manager holds approvals + grants. Safe for concurrent use.
type Manager struct {
	mu        sync.Mutex
	approvals map[string]*Approval
	grants    []Grant
	stats     Stats
	now       func() time.Time
	records   []AutoReviewRecord
	// Consecutive reviewer rejections; 3 pauses auto-review
	// (circuit breaker) until the user resumes it.
	reviewRejectStreak int
	autoPaused         bool
	// Last review-queue poll per reviewer token. Without a
	// consumer the grey queue just waits for the user; recording
	// polls makes "no reviewer attached" visible instead of
	// looking like auto-review is working.
	reviewerSeen map[string]time.Time
}

func NewManager() *Manager {
	return &Manager{approvals: map[string]*Approval{}, reviewerSeen: map[string]time.Time{}, now: time.Now}
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// cloneApproval deep-copies an approval: Request.Args,
// Decision.Reasons and DecidedAt are reference fields, so a
// shallow *a copy shares them with the stored approval — a
// caller mutating (or JSON-marshaling after the lock) the copy
// raced/corrupted the manager's state. Every approval leaving
// the manager, and every request/decision entering it, goes
// through here.
func cloneApproval(a Approval) Approval {
	a.Request.Args = append([]string(nil), a.Request.Args...)
	a.Decision.Reasons = append([]string(nil), a.Decision.Reasons...)
	if a.DecidedAt != nil {
		t := *a.DecidedAt
		a.DecidedAt = &t
	}
	return a
}

func cloneRequest(req Request) Request {
	req.Args = append([]string(nil), req.Args...)
	return req
}

func cloneDecision(dec Decision) Decision {
	dec.Reasons = append([]string(nil), dec.Reasons...)
	return dec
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
			cp := cloneApproval(*a)
			return &cp
		}
	}
	a := &Approval{
		ID: newID("appr_"), PayloadHash: hash, Request: cloneRequest(req), Decision: cloneDecision(dec),
		FullText: req.FullText(), Status: "pending",
		CreatedAt: now, ExpiresAt: now.Add(ApprovalTTL),
	}
	m.approvals[a.ID] = a
	m.stats.Asked++
	cp := cloneApproval(*a)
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
			out = append(out, cloneApproval(*a))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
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
	return cloneApproval(*a), true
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
		return cloneApproval(*a), fmt.Errorf("approval is %s, cannot decide again", a.Status)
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
	return cloneApproval(*a), nil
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
	out := m.stats
	if m.stats.ScreenByCode != nil {
		out.ScreenByCode = map[string]int{}
		for k, v := range m.stats.ScreenByCode {
			out.ScreenByCode[k] = v
		}
	}
	return out
}

// --- auto-review (scheme 1) ---

// AutoPaused reports the circuit-breaker state.
func (m *Manager) AutoPaused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.autoPaused
}

// ResumeAutoReview clears the circuit breaker (user action).
// Reports whether it was actually paused, so the caller can
// audit a real recovery differently from a no-op resume.
func (m *Manager) ResumeAutoReview() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	was := m.autoPaused
	m.autoPaused = false
	m.reviewRejectStreak = 0
	m.stats.AutoReviewPaused = false
	return was
}

func (m *Manager) addRecordLocked(r AutoReviewRecord) {
	r.At = m.now()
	m.records = append([]AutoReviewRecord{r}, m.records...)
	if len(m.records) > 100 {
		m.records = m.records[:100]
	}
}

// RecordAutoSafe logs a rule-table direct approval.
func (m *Manager) RecordAutoSafe(req Request, dec Decision, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.AutoApproved++
	m.addRecordLocked(AutoReviewRecord{
		Kind: "safe", Verdict: "approved", Reason: reason,
		Rule: dec.Rule, TaskID: req.TaskID, FullText: req.FullText(),
	})
}

// MarkReviewQueued parks a grey approval for the reviewer queue.
func (m *Manager) MarkReviewQueued(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.approvals[id]; ok && a.Status == "pending" && a.ReviewState == "" {
		a.ReviewState = "queued"
		m.stats.ReviewQueued++
		// Nobody reviewing must degrade to waiting for the user,
		// not to expiring unseen: queued cards live longer.
		a.ExpiresAt = m.now().Add(30 * time.Minute)
	}
}

// ReviewerOnlineWindow is how recent a review-queue poll must be
// (consumer polls between cards; one card may take its 120s
// timeout, so the window must exceed that or a busy reviewer
// reads as offline)
// for the reviewer to count as online/attached.
const ReviewerOnlineWindow = 300 * time.Second

// ReviewerStatus is the reviewer-visibility snapshot exposed to
// the local UI: current grey queue depth plus whether any
// reviewer has polled recently (and when the latest poll was).
type ReviewerStatus struct {
	QueueDepth int        `json:"review_queue_depth"`
	Online     bool       `json:"reviewer_online"`
	LastSeen   *time.Time `json:"reviewer_last_seen,omitempty"`
}

// RecordReviewerSeen stamps a review-queue poll by token.
func (m *Manager) RecordReviewerSeen(tokenID string) {
	if tokenID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reviewerSeen == nil {
		m.reviewerSeen = map[string]time.Time{}
	}
	m.reviewerSeen[tokenID] = m.now()
}

// ReviewerStatus reports queue depth (pending, queued, unexpired)
// and reviewer liveness from the latest poll across tokens.
func (m *Manager) ReviewerStatus() ReviewerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	st := ReviewerStatus{}
	for _, a := range m.approvals {
		if a.Status == "pending" && now.After(a.ExpiresAt) {
			a.Status = "expired"
		}
		if a.Status == "pending" && a.ReviewState == "queued" {
			st.QueueDepth++
		}
	}
	for _, seen := range m.reviewerSeen {
		if st.LastSeen == nil || seen.After(*st.LastSeen) {
			t := seen
			st.LastSeen = &t
		}
	}
	st.Online = st.LastSeen != nil && !st.LastSeen.Before(now.Add(-ReviewerOnlineWindow))
	return st
}

// ReviewQueue lists grey approvals awaiting an independent
// reviewer, excluding the caller's own requests (the requesting
// token never sees or judges its own card; token-level only).
func (m *Manager) ReviewQueue(excludeToken string) []Approval {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	out := []Approval{}
	for _, a := range m.approvals {
		if a.Status == "pending" && now.After(a.ExpiresAt) {
			a.Status = "expired"
		}
		if a.Status == "pending" && a.ReviewState == "queued" && a.Request.TokenID != excludeToken {
			out = append(out, cloneApproval(*a))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// ReviewVerdict applies an independent reviewer's decision.
// Approve decides the approval (hash binding unchanged); reject
// hands the card back to the user still pending and feeds the
// circuit breaker. Returns (approval, pausedNow, error).
func (m *Manager) ReviewVerdict(id, reviewerToken string, approve bool, reason string) (Approval, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[id]
	if !ok {
		return Approval{}, false, fmt.Errorf("approval not found")
	}
	if reviewerToken == "" || reviewerToken == a.Request.TokenID {
		return cloneApproval(*a), false, fmt.Errorf("申请这个动作的 token 不能裁决自己的卡，要换独立审查者身份")
	}
	if a.Status == "pending" && m.now().After(a.ExpiresAt) {
		a.Status = "expired"
	}
	if a.Status != "pending" || a.ReviewState != "queued" {
		return cloneApproval(*a), false, fmt.Errorf("approval is %s/%s, not awaiting review", a.Status, a.ReviewState)
	}
	a.ReviewerID = reviewerToken
	a.ReviewReason = strings.TrimSpace(reason)
	if approve {
		now := m.now()
		a.Status = "approved"
		a.ReviewState = "approved"
		a.DecidedAt = &now
		a.ExpiresAt = now.Add(ApprovalTTL)
		a.Reason = "独立审查批准：" + a.ReviewReason
		m.stats.ReviewApproved++
		m.stats.Approved++
		m.reviewRejectStreak = 0
		m.addRecordLocked(AutoReviewRecord{
			ApprovalID: a.ID, Kind: "reviewer", Verdict: "approved",
			Reason: a.ReviewReason, ReviewerID: reviewerToken,
			Rule: a.Decision.Rule, TaskID: a.Request.TaskID, FullText: a.FullText,
		})
		return cloneApproval(*a), false, nil
	}
	a.ReviewState = "rejected"
	m.stats.ReviewRejected++
	m.reviewRejectStreak++
	m.addRecordLocked(AutoReviewRecord{
		ApprovalID: a.ID, Kind: "reviewer", Verdict: "rejected",
		Reason: a.ReviewReason, ReviewerID: reviewerToken,
		Rule: a.Decision.Rule, TaskID: a.Request.TaskID, FullText: a.FullText,
	})
	pausedNow := false
	if m.reviewRejectStreak >= 3 && !m.autoPaused {
		m.autoPaused = true
		m.stats.BreakerTrips++
		m.stats.AutoReviewPaused = true
		pausedNow = true
	}
	return cloneApproval(*a), pausedNow, nil
}

// AutoReviewRecords lists recent auto-approve outcomes, newest first.
func (m *Manager) AutoReviewRecords() []AutoReviewRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]AutoReviewRecord(nil), m.records...)
}

// RecordFull logs a full-access release for the dashboard list.
// RecordScreen counts one fast-screen verdict by class+code.
func (m *Manager) RecordScreen(r ScreenResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch r.Class {
	case AutoSafe:
		m.stats.ScreenSafe++
	case AutoGrey:
		m.stats.ScreenGrey++
	default:
		m.stats.ScreenNever++
	}
	if m.stats.ScreenByCode == nil {
		m.stats.ScreenByCode = map[string]int{}
	}
	m.stats.ScreenByCode[r.Code]++
}

func (m *Manager) RecordFull(req Request, dec Decision) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.FullApproved++
	m.addRecordLocked(AutoReviewRecord{
		Kind: "full", Verdict: "approved", Reason: "完全允许档位放行",
		Rule: dec.Rule, TaskID: req.TaskID, FullText: req.FullText(),
	})
}
