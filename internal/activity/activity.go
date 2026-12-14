// Package activity is the live-work layer that replaced in-app
// approval (2026-12-08): Muse must report progress before it may
// call tools, the gateway records every call as an activity event,
// and the floating window / dashboard render from this store.
// Approval itself belongs to the Muse app; the gateway keeps the
// hard boundaries (token switches, authorized directories) plus
// per-tool tiers and the report-or-no-call rule.
package activity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/atomicfile"
)

// Modes: the global strictness selector. It controls how long a
// progress report stays fresh.
const (
	ModeStrict   = "strict"
	ModeStandard = "standard"
	ModeLoose    = "loose"
)

// Tool tiers, Claude-style: always allow / needs approval / blocked.
// "Needs approval" maps to the report rule: the call needs a fresh
// progress report and is highlighted in the floating window.
const (
	TierAllow = "allow"
	TierAsk   = "ask"
	TierBlock = "block"
)

// Gateway tools Muse can call. Report is always allowed (it is the
// bootstrap); the rest carry a tier.
var Tools = []string{"list", "read", "search", "write", "mkdir", "exec"}

func defaultTiers() map[string]string {
	return map[string]string{
		"list": TierAllow, "read": TierAllow, "search": TierAllow,
		"write": TierAsk, "mkdir": TierAsk, "exec": TierAsk,
	}
}

// Report is one progress report from a Muse token.
type Report struct {
	TokenID  string    `json:"token_id"`
	Project  string    `json:"project"`
	Progress int       `json:"progress"`
	Doing    string    `json:"doing"`
	Purpose  string    `json:"purpose"`
	At       time.Time `json:"at"`
}

// Event is one recorded tool call.
type Event struct {
	ID           int64     `json:"id"`
	At           time.Time `json:"at"`
	TokenID      string    `json:"token_id"`
	Tool         string    `json:"tool"`
	Target       string    `json:"target"`
	Bytes        int64     `json:"bytes,omitempty"`
	LinesAdded   int       `json:"lines_added,omitempty"`
	LinesRemoved int       `json:"lines_removed,omitempty"`
	DurationMs   int64     `json:"duration_ms"`
	Status       string    `json:"status"` // ok | error | blocked
	Highlight    bool      `json:"highlight,omitempty"`
	TaskID       string    `json:"task_id,omitempty"`
	Category     string    `json:"category,omitempty"`
	Detail       string    `json:"detail,omitempty"`
	JobID        string    `json:"job_id,omitempty"`
	Output       string    `json:"output,omitempty"`
	// Summary is set only on the explicit finish event; the
	// frontend renders the completion block from it, never by
	// guessing which narration was last.
	Summary *FinishSummary `json:"summary,omitempty"`
	// ReasonCode/NextStep structure blocked events so the UI
	// never guesses the cause from substrings.
	ReasonCode string `json:"reason_code,omitempty"`
	// Source: who produced a directive/system event — "user"
	// (real steering), "system" (pause/stop/confirm/auto), or
	// "stall-feedback" (automatic). Empty = legacy event; the
	// frontend classifies those by text. Root fix for auto
	// feedback rendering as the user's own instruction card.
	Source   string `json:"source,omitempty"`
	NextStep string `json:"next_step,omitempty"`
	// Security: approval rejection / 403 / sensitive-path anchor.
	// Pinned at the top of the stream, never folded (item 5).
	Security bool `json:"security,omitempty"`
	// Policy: rule-table verdict that judged this call
	// (allow|ask|deny + rule id), for audit/stats.
	Policy string `json:"policy,omitempty"`
}

// FinishSummary is the structured completion report: conclusion,
// verification evidence, changed files.
type FinishSummary struct {
	Conclusion string    `json:"conclusion"`
	Evidence   []string  `json:"evidence"`
	Files      *[]string `json:"files"`
}

// Settings persists mode + tool tiers in the data directory.
type Settings struct {
	Mode  string            `json:"mode"`
	Tiers map[string]string `json:"tiers"`
	// RepoURL is where ONBOARDING.md lives (the published project
	// repo). Empty until the repo is published; the wizard then
	// falls back to short human steps in the copied sentence.
	RepoURL string `json:"repo_url,omitempty"`
	// OsakaGatewayURL is the public Osaka gateway entry (https).
	// Empty until the gateway is actually exposed; when set, the
	// onboard sentence carries only this entry + the invite code.
	OsakaGatewayURL string `json:"osaka_gateway_url,omitempty"`
	// AutoContinue: on by default (user asked), toggleable. Eligible waiting-confirmation
	// waits in an authorized workspace auto-release after a short
	// visible countdown; sensitive waits still need the user.
	AutoContinue bool `json:"auto_continue"`
	// ApprovalMode: Codex three tiers (2026-12-14 user order):
	// "ask" Ask for approval (default, out-of-scope asks user),
	// "auto" Approve for me (rule-safe direct + independent
	// reviewer, never-class still asks), "full" Full access
	// (most ask-tier actions release unasked; protected-read /
	// out-of-scope / cross-node still card, deny hard lines still
	// refuse, sandbox switch stays separate). Empty = migrate from
	// AutoContinue (true -> auto, false -> ask).
	ApprovalMode string `json:"approval_mode,omitempty"`
	// Sandbox (item 4, user re-enabled 2026-12-14): restricted
	// token + job-object limits for exec children. Default ON;
	// nil = default. NetAllowlist is recorded and shown; network
	// enforcement degrades honestly where the platform cannot
	// enforce it (see exec.SandboxStatus).
	SandboxEnabled *bool    `json:"sandbox_enabled,omitempty"`
	NetAllowlist   []string `json:"net_allowlist,omitempty"`
}

// Events are stored per task (2026-12-13 phase 2): a long task
// keeps its own 2000 events instead of competing for one global
// 300-event pool that beheaded the stream. Orphan events (no
// task_id) keep a small bucket.
const maxEventsPerTask = 2000
const maxOrphanEvents = 300

// Store holds reports, events and settings. Reports and events are
// in-memory (a restart means Muse reports again, the safe
// direction); settings persist to disk.
// Seen is the sticky per-token onboarding evidence: first report
// and first successful list. It persists across restarts and is
// not evicted by the activity ring, so the wizard step-4 check
// cannot lose a connection that already happened.
type Seen struct {
	Reported bool      `json:"reported"`
	Listed   bool      `json:"listed"`
	At       time.Time `json:"at"`
}

type Store struct {
	mu           sync.Mutex
	reports      map[string]Report
	eventsByTask map[string][]Event
	eventsPath   string
	nextID       int64
	settings     Settings
	path         string
	seen         map[string]Seen
	seenPath     string
	version      int64
	tasks        map[string]*Task
	stallStats   StallStats
	taskSeq      int64
	fileClaims   map[string]string
	tasksPath    string
	subs         map[chan int64]struct{}
}

// NewStore loads settings from dir/settings.json (defaults when
// missing or unreadable).
func NewStore(dir string) *Store {
	s := &Store{
		reports:      map[string]Report{},
		settings:     Settings{Mode: ModeStandard, Tiers: defaultTiers(), AutoContinue: false, ApprovalMode: ApprovalAsk},
		path:         filepath.Join(dir, "settings.json"),
		seen:         map[string]Seen{},
		seenPath:     filepath.Join(dir, "seen.json"),
		tasksPath:    filepath.Join(dir, "tasks.json"),
		eventsPath:   filepath.Join(dir, "events.jsonl"),
		eventsByTask: map[string][]Event{},
		tasks:        map[string]*Task{},
		fileClaims:   map[string]string{},
	}
	s.loadPersisted()
	if data, err := os.ReadFile(s.seenPath); err == nil {
		_ = json.Unmarshal(data, &s.seen)
	}
	if data, err := os.ReadFile(s.path); err == nil {
		var loaded Settings
		if json.Unmarshal(data, &loaded) == nil {
			if loaded.Mode != "" {
				s.settings.Mode = loaded.Mode
			}
			for k, v := range loaded.Tiers {
				s.settings.Tiers[k] = v
			}
			s.settings.RepoURL = loaded.RepoURL
			s.settings.OsakaGatewayURL = loaded.OsakaGatewayURL
			s.settings.AutoContinue = loaded.AutoContinue
			s.settings.ApprovalMode = loaded.ApprovalMode
			if s.settings.ApprovalMode == "" {
				// Migrate the old boolean switch: on meant auto
				// review, off meant ask. Fresh installs default ask.
				if loaded.AutoContinue {
					s.settings.ApprovalMode = ApprovalAuto
				} else {
					s.settings.ApprovalMode = ApprovalAsk
				}
			}
			s.settings.AutoContinue = s.settings.ApprovalMode != ApprovalAsk
			s.settings.SandboxEnabled = loaded.SandboxEnabled
			s.settings.NetAllowlist = loaded.NetAllowlist
		}
	}
	return s
}

func (s *Store) saveLocked() {
	data, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	_ = atomicfile.Write(s.path, data, 0o600)
}

// reportTTLLocked is the single source for report freshness:
// gate, display and lifecycle must agree, so the档位 lives only
// here (it used to be inlined in three places and could drift).
func (s *Store) reportTTLLocked() time.Duration {
	switch s.settings.Mode {
	case ModeStrict:
		return 5 * time.Minute
	case ModeLoose:
		return 30 * time.Minute
	default:
		return 10 * time.Minute
	}
}

// ReportTTL is how long a report stays fresh under the current mode.
func (s *Store) ReportTTL() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reportTTLLocked()
}

// SetReport records a progress report and returns it.
func (s *Store) SetReport(r Report) Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.At = time.Now().UTC()
	if r.Progress < 0 {
		r.Progress = 0
	}
	if r.Progress > 100 {
		r.Progress = 100
	}
	s.reports[r.TokenID] = r
	s.markSeenLocked(r.TokenID, true, false)
	s.bumpLocked()
	return r
}

// markSeenLocked records sticky onboarding evidence and persists it.
func (s *Store) markSeenLocked(tokenID string, reported, listed bool) {
	if tokenID == "" {
		return
	}
	cur := s.seen[tokenID]
	changed := (reported && !cur.Reported) || (listed && !cur.Listed)
	cur.Reported = cur.Reported || reported
	cur.Listed = cur.Listed || listed
	cur.At = time.Now().UTC()
	s.seen[tokenID] = cur
	if changed {
		if data, err := json.MarshalIndent(s.seen, "", "  "); err == nil {
			_ = os.MkdirAll(filepath.Dir(s.seenPath), 0o755)
			_ = atomicfile.Write(s.seenPath, data, 0o600)
		}
	}
}

// SeenFor returns the sticky onboarding evidence for one token.
func (s *Store) SeenFor(tokenID string) Seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen[tokenID]
}

// FreshReport returns the token's report and whether it is fresh
// enough to allow tool calls.
func (s *Store) FreshReport(tokenID string) (Report, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.reports[tokenID]
	if !ok {
		return Report{}, false
	}
	return r, time.Since(r.At) <= s.reportTTLLocked()
}

// Tier returns the tier for one gateway tool (allow when unknown).
func (s *Store) Tier(tool string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.settings.Tiers[tool]; ok {
		return t
	}
	return TierAllow
}

// Settings returns a copy of the current settings.
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	tiers := map[string]string{}
	for k, v := range s.settings.Tiers {
		tiers[k] = v
	}
	return Settings{Mode: s.settings.Mode, Tiers: tiers, RepoURL: s.settings.RepoURL, OsakaGatewayURL: s.settings.OsakaGatewayURL, AutoContinue: s.settings.ApprovalMode != ApprovalAsk, ApprovalMode: s.settings.ApprovalMode, SandboxEnabled: s.settings.SandboxEnabled, NetAllowlist: append([]string(nil), s.settings.NetAllowlist...)}
}

// SetRepoURL sets the published repo URL (may be empty) and persists.
func (s *Store) SetRepoURL(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.RepoURL = url
	s.bumpLocked()
	s.saveLocked()
}

// SetOsakaGatewayURL sets the public Osaka gateway entry (may be
// empty = gateway not exposed yet) and persists.
func (s *Store) SetOsakaGatewayURL(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.OsakaGatewayURL = url
	s.bumpLocked()
	s.saveLocked()
}

// Approval modes (Codex three tiers).
const (
	ApprovalAsk  = "ask"
	ApprovalAuto = "auto"
	ApprovalFull = "full"
)

// SetAutoContinue maps the legacy boolean onto ask/auto (never
// full: full access needs its own explicit confirmation in UI).
func (s *Store) SetAutoContinue(on bool) {
	if on {
		s.SetApprovalMode(ApprovalAuto)
	} else {
		s.SetApprovalMode(ApprovalAsk)
	}
}

// AutoContinueOn: waiting-confirm countdown release is full-mode
// only. Auto mode must not release unreviewed waits on a timer
// (scheme 1: no reviewer = wait for the user).
func (s *Store) AutoContinueOn() bool {
	return s.ApprovalMode() == ApprovalFull
}

// ApprovalMode returns the current tier, defaulting to ask.
func (s *Store) ApprovalMode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.settings.ApprovalMode {
	case ApprovalAuto, ApprovalFull:
		return s.settings.ApprovalMode
	default:
		return ApprovalAsk
	}
}

// SetApprovalMode persists the tier; invalid values are refused.
func (s *Store) SetApprovalMode(mode string) bool {
	if mode != ApprovalAsk && mode != ApprovalAuto && mode != ApprovalFull {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.ApprovalMode = mode
	s.settings.AutoContinue = mode != ApprovalAsk
	s.bumpLocked()
	s.saveLocked()
	return true
}

// SandboxOn: default ON (2026-12-14 user re-enabled sandbox).
func (s *Store) SandboxOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.SandboxEnabled == nil || *s.settings.SandboxEnabled
}

// SetSandbox toggles the exec sandbox + net allowlist, persisted.
func (s *Store) SetSandbox(on bool, netAllow []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.SandboxEnabled = &on
	if netAllow != nil {
		s.settings.NetAllowlist = netAllow
	}
	s.bumpLocked()
	s.saveLocked()
}

// NetAllowlist returns the recorded egress allowlist.
func (s *Store) NetAllowlist() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.settings.NetAllowlist...)
}

// SetMode changes the strictness mode and persists it.
func (s *Store) SetMode(mode string) bool {
	if mode != ModeStrict && mode != ModeStandard && mode != ModeLoose {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.Mode = mode
	s.bumpLocked()
	s.saveLocked()
	return true
}

// SetTier changes one tool's tier and persists it.
func (s *Store) SetTier(tool, tier string) bool {
	if tier != TierAllow && tier != TierAsk && tier != TierBlock {
		return false
	}
	known := false
	for _, t := range Tools {
		if t == tool {
			known = true
		}
	}
	if !known {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.Tiers[tool] = tier
	s.bumpLocked()
	s.saveLocked()
	return true
}

// Record appends one activity event and returns its id. The
// input is cloned first: Event.Summary is a pointer the caller
// may keep mutating after Record returns, and the stored event
// must not change (or race snapshot marshaling) under it.
func (s *Store) Record(e Event) int64 {
	e = cloneEvent(e)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	e.ID = s.nextID
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	if e.Category == "" {
		e.Category = CategoryOf(e.Tool, e.Status)
	}
	// No task_id guessing (2026-12-13): an event without an
	// explicit task_id belongs to no task. Guessing the latest
	// active task cross-wired parallel sessions; helpers inject
	// the real task_id instead.
	s.appendEventLocked(e)
	if e.TaskID != "" && e.Source == "" {
		// Only the agent's own activity refreshes the silence
		// clock. User steering / system events carry Source and
		// must not mask a real stall (they used to reset it).
		if t, ok := s.tasks[e.TaskID]; ok {
			t.LastActivityAt = e.At
			clearStallFeedbackLocked(t)
			// Count real tool calls toward plan staleness; reports
			// and blocked calls do not count.
			if e.Tool != "report" && e.Status != "blocked" {
				t.CallsSincePlanUpdate++
			}
		}
	}
	if e.Tool == "list" && e.Status == "ok" {
		s.markSeenLocked(e.TokenID, false, true)
	}
	s.bumpLocked()
	s.persistLocked()
	return e.ID
}

// UpdateEventOutput refreshes a running command event's output
// tail (incremental exec output in the feedback stream).
func (s *Store) UpdateEventOutput(id int64, output, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, bucket := range s.eventsByTask {
		for i := range bucket {
			if bucket[i].ID == id {
				if len(output) > 8192 {
					output = output[len(output)-8192:]
				}
				bucket[i].Output = output
				if status != "" {
					bucket[i].Status = status
				}
				s.bumpLocked()
				s.persistLocked()
				return
			}
		}
	}
}

// cloneEvent deep-copies an event's finish summary (the only
// reference field), for the same reason cloneTask exists:
// snapshots are marshaled after the store lock is released.
func cloneEvent(e Event) Event {
	if e.Summary != nil {
		sum := *e.Summary
		sum.Evidence = append([]string(nil), e.Summary.Evidence...)
		if e.Summary.Files != nil {
			files := append([]string(nil), (*e.Summary.Files)...)
			sum.Files = &files
		}
		e.Summary = &sum
	}
	return e
}

// Snapshot is what the floating window and dashboard poll.
type Snapshot struct {
	Mode     string   `json:"mode"`
	TTLMin   int      `json:"report_ttl_min"`
	Reports  []Report `json:"reports"`
	Events   []Event  `json:"events"`
	Version  int64    `json:"version"`
	BytesMin int64    `json:"bytes_last_min"`
	Tasks    []Task   `json:"tasks"`
	// SecurityEvents: pinned anchors (rejections/403/sensitive
	// paths), newest first, never folded into the stream.
	SecurityEvents []Event `json:"security_events,omitempty"`
}

// Snapshot returns reports (newest first), the last n events
// (newest first) and the transfer volume of the last minute.
func (s *Store) Snapshot(n int) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	reports := make([]Report, 0, len(s.reports))
	for _, r := range s.reports {
		reports = append(reports, r)
	}
	for i := 0; i < len(reports); i++ {
		for j := i + 1; j < len(reports); j++ {
			if reports[j].At.After(reports[i].At) {
				reports[i], reports[j] = reports[j], reports[i]
			}
		}
	}
	all := s.allEventsLocked()
	if n <= 0 || n > len(all) {
		n = len(all)
	}
	events := make([]Event, 0, n)
	for i := len(all) - 1; i >= len(all)-n; i-- {
		events = append(events, cloneEvent(all[i]))
	}
	var bytesMin int64
	cutoff := time.Now().Add(-time.Minute)
	for _, e := range all {
		if e.At.After(cutoff) {
			bytesMin += e.Bytes
		}
	}
	ttl := int(s.reportTTLLocked().Minutes())
	var sec []Event
	for i := len(all) - 1; i >= 0 && len(sec) < 20; i-- {
		if all[i].Security {
			sec = append(sec, cloneEvent(all[i]))
		}
	}
	return Snapshot{
		Mode: s.settings.Mode, TTLMin: ttl, Reports: reports,
		Events: events, Version: s.version, BytesMin: bytesMin,
		Tasks: s.tasksSnapshotLocked(), SecurityEvents: sec,
	}
}
