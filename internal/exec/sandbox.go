package exec

import (
	"encoding/json"
	"os"
)

// sandbox.go: honest sandbox status (2026-12-14 item 4; user
// re-enabled the sandbox, reversing the 2026-12-08 cut).
//
// What is really enforced on Windows when sandbox is on:
//   - restricted token (DISABLE_MAX_PRIVILEGE: all privileges
//     dropped) via CreateRestrictedToken + CreateProcessAsUser;
//   - Job Object: kill-on-close, memory/process caps, UI limits
//     (no desktop/clipboard/global-atom/handle access).
//
// What is NOT enforced, stated plainly instead of faked:
//   - write confinement to authorized directories: a restricted
//     token alone cannot express per-directory write rules without
//     ACL surgery on the user's tree (AppContainer + package-SID
//     ACL grants), which would break build caches and mutate ACLs;
//     the gateway policy layer (protected paths + rule table) is
//     the write boundary today;
//   - network egress allowlist: no per-process firewall rule is
//     installed; the allowlist is recorded/shown and the policy
//     layer asks before network commands.
//
// The launcher writes a status file per job so the gateway/UI show
// the level that ACTUALLY ran, including degradation reasons.

type SandboxOptions struct {
	Enabled    bool
	NetAllow   []string
	StatusFile string
}

type SandboxStatus struct {
	Enabled     bool     `json:"enabled"`
	Level       string   `json:"level"` // restricted-token | job-only | off | unavailable
	Enforced    []string `json:"enforced,omitempty"`
	NotEnforced []string `json:"not_enforced,omitempty"`
	Degraded    string   `json:"degraded,omitempty"`
}

func sandboxNotEnforced() []string {
	return []string{
		"写范围未由系统强制（靠规则表+受保护路径把关）",
		"出网白名单未由系统强制（联网命令走审批）",
	}
}

func writeSandboxStatus(path string, st SandboxStatus) {
	if path == "" {
		return
	}
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

// ReadSandboxStatus reads a launcher status file (gateway side).
func ReadSandboxStatus(path string) (SandboxStatus, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SandboxStatus{}, false
	}
	var st SandboxStatus
	if json.Unmarshal(data, &st) != nil {
		return SandboxStatus{}, false
	}
	if st.Enabled && len(st.NotEnforced) == 0 {
		st.NotEnforced = sandboxNotEnforced()
	}
	return st, true
}
