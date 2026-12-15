// Package token is one token per Muse: create, rotate, disable,
// revoke. The disk file stores only SHA-256 hashes; the plaintext is
// shown once when a token is created or rotated and never again
// (design doc section 1.5 and section 3 item 1). Comparison uses
// constant-time comparison of the hashes, never == on strings.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Status values for a token. Revoke deletes the token instead of
// marking it: a revoked token is gone from disk entirely.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// Role values for a token. Worker is the ordinary Muse account
// credential (absent in old records = worker). Reviewer is the
// cloud independent-review process identity (2026-12-15): it
// holds no operation scopes and no roots, and the gateway
// confines it to the review queue / verdict / whoami routes —
// it can judge grey approvals but can never touch files, exec,
// mesh or reports. The role is enforced in middleware, not by
// scopes alone, so even a mis-edited scope cannot widen it.
const (
	RoleWorker   = "worker"
	RoleReviewer = "reviewer"
)

// Token is one Muse's credential. Hash is the SHA-256 hex of the
// plaintext token; the plaintext itself is never stored anywhere.
type Token struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Hash string `json:"hash"`
	// Role is worker (default, absent in old records) or
	// reviewer (cloud independent-review process; see Role*).
	Role   string   `json:"role,omitempty"`
	Scopes Scopes   `json:"scopes"`
	Roots  []string `json:"roots"`
	Status string   `json:"status"`
	// Avatar is the account avatar as reported by Muse at knock
	// time: a local filename under <data>/avatars/, or an https URL.
	Avatar string `json:"avatar,omitempty"`
	// Device is the self-reported device name from knock time.
	Device string `json:"device,omitempty"`
	// NetworkEnabled is the per-account networking switch: may the
	// Osaka gateway auto-issue this Muse a Link (EasyTier) config.
	// Default off (absent in old records = off); the user toggles it
	// in the account settings. It never carries a network password.
	NetworkEnabled bool `json:"network_enabled,omitempty"`
	// VirtualIP is the Link (EasyTier) address MuseBridge assigned
	// this account at pairing time (10.0.0.21/24 upward). Persisted
	// so a restart never hands the same address to another node.
	VirtualIP string `json:"virtual_ip,omitempty"`
	// Mesh holds the MuseMesh matrix switches for this node. All
	// default off (absent in old records = off). CrossExec is the
	// experimental direct-execution switch; ExecWhitelist lists
	// command prefixes that may run without per-call user approval.
	Mesh      MeshPerms `json:"mesh,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Public is the token as the local UI may show it: everything except
// the hash. The hash never leaves the store, not even to the local UI.
type Public struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Role           string    `json:"role"`
	Scopes         Scopes    `json:"scopes"`
	Roots          []string  `json:"roots"`
	Status         string    `json:"status"`
	Avatar         string    `json:"avatar,omitempty"`
	Device         string    `json:"device,omitempty"`
	NetworkEnabled bool      `json:"network_enabled"`
	VirtualIP      string    `json:"virtual_ip,omitempty"`
	Mesh           MeshPerms `json:"mesh"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// EffectiveRole returns the token's role: reviewer only when
// stored as such, worker otherwise (old records have no role).
func (t *Token) EffectiveRole() string {
	if t.Role == RoleReviewer {
		return RoleReviewer
	}
	return RoleWorker
}

// Public returns the token without its hash. A reviewer is
// always projected with no scopes, roots, networking or mesh
// permissions, even if a legacy/hand-edited record carries
// some: the projection must not advertise widened state the
// gateway will never honour.
func (t *Token) Public() Public {
	roots := make([]string, len(t.Roots))
	copy(roots, t.Roots)
	p := Public{
		ID: t.ID, Name: t.Name, Role: t.EffectiveRole(), Scopes: t.Scopes, Roots: roots,
		Status: t.Status, Avatar: t.Avatar, Device: t.Device, NetworkEnabled: t.NetworkEnabled, VirtualIP: t.VirtualIP, Mesh: t.Mesh.Normalized(), CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
	if t.EffectiveRole() == RoleReviewer {
		p.Scopes = Scopes{}
		p.Roots = []string{}
		p.NetworkEnabled = false
		p.VirtualIP = ""
		p.Mesh = MeshPerms{Role: MeshRoleReport}.Normalized()
	}
	return p
}

// NewID returns a random token id ("tok_" + 16 hex chars).
func NewID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random token id: %w", err)
	}
	return "tok_" + hex.EncodeToString(b[:]), nil
}

// GeneratePlaintext returns a fresh token plaintext ("mbt_" + 32
// random bytes, base64url). The caller stores only its hash.
func GeneratePlaintext() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random token: %w", err)
	}
	return "mbt_" + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// HashPlaintext returns the SHA-256 hex of the plaintext. This is the
// only form of a token that ever reaches disk, logs, or API responses.
func HashPlaintext(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// Matches reports whether plaintext hashes to the token's stored hash.
// The comparison is constant-time over the decoded hash bytes; the
// plaintext itself is never compared with == and never logged.
func (t *Token) Matches(plaintext string) bool {
	sum := sha256.Sum256([]byte(plaintext))
	want, err := hex.DecodeString(t.Hash)
	if err != nil || len(want) != len(sum) {
		return false
	}
	return subtle.ConstantTimeCompare(sum[:], want) == 1
}

// AllowsOp reports whether this token may perform op. A disabled
// token allows nothing; a reviewer token allows no operation at
// all, even if its stored scopes were somehow widened.
func (t *Token) AllowsOp(op Op) bool {
	return t.Status == StatusActive && t.EffectiveRole() != RoleReviewer && t.Scopes.Allows(op)
}

// AllowsPath reports whether abs (already resolved through the path
// guard) sits inside one of this token's allowed directory subtrees.
// Comparison is case-insensitive, the way Windows paths are.
func (t *Token) AllowsPath(abs string) bool {
	for _, root := range t.Roots {
		if insidePath(abs, root) {
			return true
		}
	}
	return false
}

// insidePath reports whether abs is base itself or below it, comparing
// case-insensitively. Both paths must already be clean.
func insidePath(abs, base string) bool {
	abs = strings.TrimRight(abs, `\`)
	base = strings.TrimRight(base, `\`)
	if strings.EqualFold(abs, base) {
		return true
	}
	if !strings.HasSuffix(base, `\`) {
		base += `\`
	}
	return len(abs) > len(base) && strings.EqualFold(abs[:len(base)], base)
}

// Mesh roles: one tier per node instead of five independent
// switches that were easy to mis-set (e.g. cross_exec on while
// file transfer off, folder_delete without remote_folder).
//   - report: heartbeat/report/task descriptions only (default)
//   - file:   + file transfer and remote-folder read; folder
//     write/delete stay separate opt-ins inside this tier
//   - exec:   + cross-node execution (still per-call approval
//     unless whitelisted)
const (
	MeshRoleReport = "report"
	MeshRoleFile   = "file"
	MeshRoleExec   = "exec"
)

// MeshPerms are the per-node MuseMesh matrix permissions. Role is
// the tier the user picks in the node console; the booleans are
// the enforced switches kept in sync by Normalize (and kept for
// backward compatibility with records written before roles: a
// record with no role derives its tier from the switches, and
// the Can* helpers preserve the exact legacy switch semantics).
type MeshPerms struct {
	Role          string   `json:"role,omitempty"`
	FileTransfer  bool     `json:"file_transfer"`
	RemoteFolder  bool     `json:"remote_folder"`
	FolderWrite   bool     `json:"folder_write"`
	FolderDelete  bool     `json:"folder_delete"`
	CrossExec     bool     `json:"cross_exec"`
	ExecWhitelist []string `json:"exec_whitelist,omitempty"`
}

// EffectiveRole returns the node's tier: the stored role when
// valid, else derived from the legacy switches (migration path
// for pre-role records — nothing is silently widened: exec only
// if cross_exec was on, file only if a file switch was on).
func (m MeshPerms) EffectiveRole() string {
	switch m.Role {
	case MeshRoleReport, MeshRoleFile, MeshRoleExec:
		return m.Role
	}
	switch {
	case m.CrossExec:
		return MeshRoleExec
	case m.FileTransfer || m.RemoteFolder:
		return MeshRoleFile
	default:
		return MeshRoleReport
	}
}

// Normalize validates the role and syncs the switches to it.
// A stored role wins over the switches (the console edits the
// role; switches are its projection). FolderWrite/FolderDelete
// are preserved inside file/exec tiers and forced off in report.
// With no role (legacy client/record) the role is filled in from
// the switches without changing any switch.
func (m *MeshPerms) Normalize() error {
	if m.Role == "" {
		m.Role = m.EffectiveRole()
		return nil
	}
	switch m.Role {
	case MeshRoleReport:
		m.FileTransfer, m.RemoteFolder = false, false
		m.FolderWrite, m.FolderDelete, m.CrossExec = false, false, false
	case MeshRoleFile:
		m.FileTransfer, m.RemoteFolder, m.CrossExec = true, true, false
	case MeshRoleExec:
		m.FileTransfer, m.RemoteFolder, m.CrossExec = true, true, true
	default:
		return fmt.Errorf("mesh role %q invalid (report|file|exec)", m.Role)
	}
	return nil
}

// Normalized returns a normalized copy (for display/API output so
// the console always sees a role, even for pre-role records).
func (m MeshPerms) Normalized() MeshPerms {
	_ = m.Normalize()
	return m
}

func (m MeshPerms) roleAtLeast(role string) bool {
	rank := map[string]int{MeshRoleReport: 0, MeshRoleFile: 1, MeshRoleExec: 2}
	return rank[m.EffectiveRole()] >= rank[role]
}

// CanFileTransfer / CanFolder* / CanCrossExec are the single
// enforcement predicates the gateway uses: tier AND switch, so a
// legacy record keeps its exact old behavior and a role record
// can never exceed its tier even if switches drift.
func (m MeshPerms) CanFileTransfer() bool { return m.roleAtLeast(MeshRoleFile) && m.FileTransfer }
func (m MeshPerms) CanFolderRead() bool   { return m.roleAtLeast(MeshRoleFile) && m.RemoteFolder }
func (m MeshPerms) CanFolderWrite() bool  { return m.CanFolderRead() && m.FolderWrite }
func (m MeshPerms) CanFolderDelete() bool { return m.CanFolderRead() && m.FolderDelete }
func (m MeshPerms) CanCrossExec() bool    { return m.roleAtLeast(MeshRoleExec) && m.CrossExec }

// Empty reports whether the mesh permissions grant nothing:
// report tier (or unset) with every switch off and no whitelist.
func (m MeshPerms) Empty() bool {
	return (m.Role == "" || m.Role == MeshRoleReport) &&
		!m.FileTransfer && !m.RemoteFolder && !m.FolderWrite &&
		!m.FolderDelete && !m.CrossExec && len(m.ExecWhitelist) == 0
}

// shellMetaChars can never appear in a whitelisted command or entry:
// matching is exact argv words, there is no shell to interpret them,
// and allowing them would only invite concatenation bypasses. The
// set covers POSIX shell syntax plus cmd.exe / PowerShell specials
// (%VAR%, ^escape, quotes, backslash paths, [ ] globbing): a command
// or entry containing any of them always needs manual approval.
// Note this means a whitelisted entry cannot spell a Windows path
// with backslashes — whitelist the bare program name instead. The
// console UI mirrors this exact set (Accounts.tsx SHELL_META);
// keep the two in sync.
const shellMetaChars = ";&|$`><(){}*?~#!%^\"'\\[]\n\r"

// ExecWhitelist limits, enforced on every save (console handler).
const (
	MaxExecWhitelistEntries = 32
	MaxExecWhitelistEntry   = 256
)

// ValidateExecWhitelist checks and normalizes whitelist entries for
// storage: each entry is whitespace-collapsed to single-space argv
// words ("git  status " -> "git status"), duplicates are dropped,
// and empty entries, shell metacharacters and control characters are
// rejected — such an entry could never match (Whitelisted refuses
// those commands) and would only mislead the user into thinking a
// command is approved. Returns the normalized list to store.
func ValidateExecWhitelist(entries []string) ([]string, error) {
	if len(entries) > MaxExecWhitelistEntries {
		return nil, fmt.Errorf("exec whitelist too long: %d entries, max %d",
			len(entries), MaxExecWhitelistEntries)
	}
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if strings.ContainsAny(entry, shellMetaChars) {
			return nil, fmt.Errorf("exec whitelist entry %q contains shell metacharacters; entries are exact command words, no pipes, redirects or chaining", entry)
		}
		for _, r := range entry {
			if (r < 0x20 && r != '\t') || r == 0x7f {
				return nil, fmt.Errorf("exec whitelist entry %q contains control characters", entry)
			}
		}
		normalized := strings.Join(strings.Fields(entry), " ")
		if normalized == "" {
			return nil, fmt.Errorf("exec whitelist entry is empty")
		}
		if len(normalized) > MaxExecWhitelistEntry {
			return nil, fmt.Errorf("exec whitelist entry too long: %d chars, max %d",
				len(normalized), MaxExecWhitelistEntry)
		}
		if seen[normalized] {
			continue
		}
		seen[normalized] = true
		out = append(out, normalized)
	}
	return out, nil
}

// Whitelisted reports whether command is an exact argv-prefix match
// of an approved entry AND contains no shell metacharacters. Prefix
// string matching alone is bypassable by shell concatenation
// ("echo ok; rm ..."), so both checks are mandatory: any of
// shellMetaChars character disqualifies, and the
// entry's words must equal the command's leading words exactly.
// Whitelisting a program still trusts its flags (e.g. find -exec,
// git -c): the console warns about this; entries should pin the
// subcommand, not just the program, where flags can execute.
func (m MeshPerms) Whitelisted(command string) bool {
	if strings.ContainsAny(command, shellMetaChars) {

		return false
	}
	words := strings.Fields(command)
	if len(words) == 0 {
		return false
	}
	for _, entry := range m.ExecWhitelist {
		ew := strings.Fields(entry)
		if len(ew) == 0 || len(ew) > len(words) {
			continue
		}
		match := true
		for i := range ew {
			if ew[i] != words[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
