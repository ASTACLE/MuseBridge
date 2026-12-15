package token

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Op is one operation switch on a token (design doc section 1.5:
// search / read / write / exec, each on or off per token).
type Op string

const (
	OpSearch Op = "search"
	OpRead   Op = "read"
	OpWrite  Op = "write"
	OpExec   Op = "exec"
)

// Scopes is the per-token operation switches.
type Scopes struct {
	Search bool `json:"search"`
	Read   bool `json:"read"`
	Write  bool `json:"write"`
	Exec   bool `json:"exec"`
}

// Allows reports whether op is switched on.
func (s Scopes) Allows(op Op) bool {
	switch op {
	case OpSearch:
		return s.Search
	case OpRead:
		return s.Read
	case OpWrite:
		return s.Write
	case OpExec:
		return s.Exec
	}
	return false
}

// Any reports whether at least one switch is on. A token with
// everything off can do nothing, so the local UI refuses to create one.
func (s Scopes) Any() bool {
	return s.Search || s.Read || s.Write || s.Exec
}

// ValidateCreate checks a create/rotate request's inputs before any
// token is minted: a name, at least one operation switched on, and
// roots that are absolute paths. Whether the roots are inside the
// 1MCP allowed directories is checked separately by the caller, which
// has the MCP client (store.go has none).
// ValidateName checks only the display name. Reviewer tokens
// carry no scopes/roots, so this is their whole validation.
func ValidateName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("先给这个账号起个名字")
	}
	if len(name) > 64 {
		return fmt.Errorf("名字太长了，最多 64 个字")
	}
	return nil
}

func ValidateCreate(name string, scopes Scopes, roots []string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if !scopes.Any() {
		return fmt.Errorf("至少勾一个权限（搜索、读、写、执行）")
	}
	if len(roots) == 0 {
		return fmt.Errorf("先选一个工作区")
	}
	seen := map[string]bool{}
	for _, r := range roots {
		if r == "" {
			return fmt.Errorf("工作区不能为空")
		}
		if !filepath.IsAbs(r) && (len(r) < 2 || r[1] != ':') {
			return fmt.Errorf("工作区「%s」不对：选一个项目文件夹", r)
		}
		clean := filepath.Clean(r)
		key := strings.ToLower(clean)
		if seen[key] {
			return fmt.Errorf("工作区「%s」重复了", r)
		}
		seen[key] = true
	}
	return nil
}

// CleanRoots normalizes roots to clean absolute paths.
func CleanRoots(roots []string) []string {
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		out = append(out, filepath.Clean(r))
	}
	return out
}
