package activity

import (
	"path/filepath"
	"strings"
	"time"
)

// signals.go: multi-source liveness + anti-fake-life (2026-12-14
// item 1). The sentinel lives in the MuseMesh node binary (not a
// standalone script); it reports what it can really measure on the
// agent's machine: effective file changes, child-process CPU/IO
// deltas, network byte deltas and tool-call increments. MB judges
// here and never invents a signal it cannot see: a heartbeat whose
// deltas are all zero is display-only and does not move any clock.
//
// Stall is a dual-clock judgement: BOTH the compute clock (real
// CPU/IO/network/tool activity or a running exec job) AND the
// progress clock (report / plan advance / gateway tool call /
// effective diff) must be stale before feedback counts. One fresh
// clock is enough to say "working", which kills the old false
// alarms during long local builds without letting a bare timer
// fake life.

// Signals is one sentinel measurement batch. Deltas are since the
// sentinel's previous report; zero means "nothing measured", not
// "measured zero activity forever".
type Signals struct {
	ChangedPaths   []string `json:"changed_paths,omitempty"`
	DiffLines      int      `json:"diff_lines,omitempty"`       // added+removed, comment/blank-only already excluded by node when it can tell
	ChildCPUMs     int64    `json:"child_cpu_ms,omitempty"`     // CPU time consumed by agent child processes
	ChildIOBytes   int64    `json:"child_io_bytes,omitempty"`   // read+write bytes of child processes
	NetBytes       int64    `json:"net_bytes,omitempty"`        // network bytes moved by child processes
	ToolCallsDelta int      `json:"tool_calls_delta,omitempty"` // local tool invocations the node observed
	// LegacyFiles: pre-signals nodes send only a changed-file
	// count; counted as effective (no path filter possible).
	LegacyFiles int `json:"-"`
}

// EffectivePaths filters changed paths down to real work: temp,
// log, cache, build-output and editor-swap churn does not count as
// progress (anti fake-life by touching junk files).
func EffectivePaths(paths []string) []string {
	out := []string{}
	for _, p := range paths {
		if IsChurnPath(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

var churnDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true, "build": true,
	"target": true, "__pycache__": true, ".next": true, "coverage": true,
	".venv": true, "venv": true, ".cache": true, "tmp": true, "temp": true,
	".idea": true, ".vscode": true, ".turbo": true, "out": true,
}

var churnSuffixes = []string{".log", ".tmp", ".swp", ".swo", ".pyc", ".tsbuildinfo", "~"}

// IsChurnPath reports whether a path is temp/log/cache churn.
func IsChurnPath(p string) bool {
	parts := strings.FieldsFunc(strings.ToLower(p), func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		if churnDirs[part] {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(p))
	for _, suf := range churnSuffixes {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	return false
}

// hasCompute reports whether the batch proves real compute/network
// interaction (not just file touches).
func (sg Signals) hasCompute() bool {
	return sg.ChildCPUMs > 0 || sg.ChildIOBytes > 0 || sg.NetBytes > 0 || sg.ToolCallsDelta > 0
}

// HeartbeatSignals records one multi-source sentinel batch.
// effectiveFiles is returned for the response/UI. Rules:
//   - effective diff (paths after churn filter, or DiffLines>0 when
//     the node already filtered) moves both clocks;
//   - compute deltas move only the compute clock;
//   - an all-zero batch moves nothing (no fake life).
func (s *Store) HeartbeatSignals(taskID, phase, detail string, sg Signals) (Task, []Directive, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[taskID]
	if !ok {
		return Task{}, nil, 0, false
	}
	now := time.Now().UTC()
	s.stallStats.Heartbeats++
	if phase != "" {
		t.HeartbeatPhase = phase
	}
	if detail != "" {
		t.HeartbeatDetail = detail
	}
	effective := EffectivePaths(sg.ChangedPaths)
	effCount := len(effective)
	if effCount == 0 && len(sg.ChangedPaths) == 0 && sg.LegacyFiles > 0 {
		effCount = sg.LegacyFiles
	} else if effCount == 0 && len(sg.ChangedPaths) == 0 && sg.DiffLines > 0 {
		// Node sent a pre-filtered diff size without paths.
		effCount = 1
	}
	if effCount > 0 {
		if t.StallFeedbackCount > 0 {
			s.stallStats.FalseAlarms++
		}
		t.LastHeartbeatAt = &now
		t.HeartbeatFiles = effCount
		t.LastProgressAt = &now
		t.ChurnFiles += effCount
		t.ChurnLines += sg.DiffLines
		clearStallFeedbackLocked(t)
	}
	if sg.hasCompute() {
		t.LastComputeAt = &now
		t.HeartbeatCPUMs = sg.ChildCPUMs
		t.HeartbeatIOBytes = sg.ChildIOBytes
		t.HeartbeatNetBytes = sg.NetBytes
		if t.StallFeedbackCount > 0 && effCount == 0 {
			// Compute was happening while we cried stall: that
			// episode was a false alarm too.
			s.stallStats.FalseAlarms++
			clearStallFeedbackLocked(t)
		}
	}
	dirs := append([]Directive(nil), t.Directives...)
	s.bumpLocked()
	s.persistLocked()
	return cloneTask(t), dirs, effCount, true
}

// MarkCompute stamps the compute clock from gateway-side evidence
// (a running exec job for this task is real compute interaction).
func (s *Store) MarkCompute(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[taskID]; ok {
		now := time.Now().UTC()
		t.LastComputeAt = &now
	}
}

// dualClockStale: both clocks older than the threshold. Legacy
// tasks without the new stamps fall back to LastSeenAt for both,
// preserving the old behaviour until signals arrive.
func dualClockStale(t *Task, now time.Time, after time.Duration) bool {
	compute := t.LastSeenAt()
	if t.LastComputeAt != nil && t.LastComputeAt.After(compute) {
		compute = *t.LastComputeAt
	}
	progress := t.LastSeenAt()
	if t.LastProgressAt != nil && t.LastProgressAt.After(progress) {
		progress = *t.LastProgressAt
	}
	// Note: LastReportAt alone is not progress evidence here —
	// UpdateTask stamps LastProgressAt when a report really lands,
	// and legacy tasks fall back to LastSeenAt.
	if now.Sub(compute) > after && now.Sub(progress) > after {
		return true
	}
	// Hard cap: compute activity alone cannot fake progress
	// forever (dead loop / busywork). No effective progress for
	// 30 minutes is stall feedback territory regardless of CPU.
	return now.Sub(progress) > 30*time.Minute
}

// ScopeDeviation checks a tool target against the current plan
// step's declared scope (path prefixes). No declared scope = no
// judgement (never invent one). Returns a human note when the
// target is outside every declared prefix.
func ScopeDeviation(t Task, target string) string {
	if target == "" || t.CurrentStep < 1 || t.CurrentStep > len(t.Plan) {
		return ""
	}
	scope := t.Plan[t.CurrentStep-1].Scope
	if len(scope) == 0 {
		return ""
	}
	norm := func(p string) string {
		return strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	}
	nt := norm(target)
	for _, pre := range scope {
		np := strings.TrimSuffix(norm(pre), "/")
		if nt == np || strings.HasPrefix(nt, np+"/") || strings.Contains(nt, "/"+np+"/") || strings.HasPrefix(nt, np) {
			return ""
		}
	}
	return "这次操作的目标不在当前步骤声明的作用域（" + strings.Join(scope, "、") + "）里，已标注偏离"
}

// ChurnWarning flags high change volume with no step completed in
// the same window (busywork / thrashing made visible, item 1).
// Thresholds are deliberately coarse: ≥40 effective files or
// ≥2000 diff lines since the last completed step.
func ChurnWarning(t Task) string {
	if t.ChurnFiles >= 40 || t.ChurnLines >= 2000 {
		return "变更量很大但这一步还没打钩（高变更低进展），看看是不是在原地打转"
	}
	return ""
}
