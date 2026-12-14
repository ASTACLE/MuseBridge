// Package files is the gateway-side file layer: root aliases, the path
// guard, content hashing, and the chunked read/write operations that
// translate the design doc section 2.1 file APIs into 1MCP tool calls.
// It never reads file contents off the disk itself, except for the
// path guard's symlink resolution (metadata only, no content).
package files

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Roots maps a short alias ("muse") to an absolute Windows directory.
// Step 3 has exactly one root; more roots arrive with tokens (step 4).
type Roots struct {
	aliases map[string]string
}

// NewRoots builds the root map from the configured workspace
// root (config.WorkspaceRoot: env or config.json, migrated from
// existing token records on first start — see cmd/musebridge).
// An empty root means unconfigured: the alias is absent and
// file routes refuse it, rather than guessing one operator's
// drive layout as every install's authorized directory.
func NewRoots(workspaceRoot string) *Roots {
	aliases := map[string]string{}
	if strings.TrimSpace(workspaceRoot) != "" {
		aliases["muse"] = workspaceRoot
	}
	return &Roots{aliases: aliases}
}

// DefaultRoots is NewRoots from the environment override only,
// for tests and tools without a data directory. Production
// wiring passes the fully resolved config value.
func DefaultRoots() *Roots {
	return NewRoots(os.Getenv("MUSEBRIDGE_WORKSPACE_ROOT"))
}

// Aliases returns the configured alias names.
func (r *Roots) Aliases() []string {
	out := make([]string, 0, len(r.aliases))
	for a := range r.aliases {
		out = append(out, a)
	}
	return out
}

// Dir returns the absolute directory for an alias.
func (r *Roots) Dir(alias string) (string, bool) {
	d, ok := r.aliases[alias]
	return d, ok
}

// Guard enforces the design doc section 3.6 path rules on top of what
// 1MCP already checks (1MCP refuses paths outside its allowed directory
// and refuses to follow junctions/symlinks out of it; the gateway
// checks again so a 1MCP regression cannot become an escape).
type Guard struct {
	roots *Roots
	// writeProtected lists absolute directories the gateway never
	// writes into (its own program directory, inside the root).
	writeProtected []string
}

// NewGuard builds a guard for the given roots. exeDir is the directory
// holding the running program (write-protected).
func NewGuard(roots *Roots, exeDir string) *Guard {
	g := &Guard{roots: roots}
	if exeDir != "" {
		g.writeProtected = append(g.writeProtected, filepath.Clean(exeDir))
	}
	return g
}

// Resolve turns (root alias, relative path) into an absolute path that
// is guaranteed inside the root, or an error. The relative path must
// use / or \ separators and must not escape with "..". Absolute
// incoming paths and drive letters are rejected: callers pass paths
// relative to the root, never absolute ones.
func (g *Guard) Resolve(root, rel string) (string, error) {
	base, ok := g.roots.Dir(root)
	if !ok {
		return "", fmt.Errorf("unknown root %q", root)
	}
	if strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("path contains NUL")
	}
	if filepath.IsAbs(rel) || len(rel) >= 2 && rel[1] == ':' {
		return "", fmt.Errorf("absolute paths are not allowed, pass a path relative to the root")
	}
	if strings.HasPrefix(rel, `\`) || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("rooted paths are not allowed, pass a path relative to the root")
	}
	rel = filepath.Clean(rel)
	if rel == "." {
		rel = ""
	}
	abs := filepath.Join(base, rel)
	if !inside(abs, base) {
		return "", fmt.Errorf("path escapes root %q", root)
	}
	// Resolve any symlink / junction on the longest existing ancestor,
	// then check again. This is metadata only (EvalSymlinks reads no
	// file content). 1MCP does the same check; the gateway repeats it.
	resolved, err := g.resolveLinks(abs)
	if err != nil {
		return "", err
	}
	if !inside(resolved, base) {
		return "", fmt.Errorf("path resolves outside root %q (symlink/junction)", root)
	}
	return resolved, nil
}

// CheckWrite rejects writes/mkdirs under write-protected directories.
func (g *Guard) CheckWrite(abs string) error {
	for _, p := range g.writeProtected {
		if inside(abs, p) {
			return fmt.Errorf("path is inside the write-protected program directory")
		}
	}
	return nil
}

// resolveLinks resolves symlinks/junctions on the longest existing
// ancestor of abs and re-appends the rest.
func (g *Guard) resolveLinks(abs string) (string, error) {
	cur := abs
	var tail []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
	resolved, err := filepath.EvalSymlinks(cur)
	if err != nil {
		// Unresolvable (removed mid-flight, odd reparse point): fall
		// back to the lexical check, which already passed.
		return abs, nil
	}
	for _, t := range tail {
		resolved = filepath.Join(resolved, t)
	}
	return resolved, nil
}

// inside reports whether abs is base itself or below it, comparing
// case-insensitively the way Windows does. Both must be clean.
func inside(abs, base string) bool {
	abs = filepath.Clean(abs)
	base = filepath.Clean(base)
	if strings.EqualFold(abs, base) {
		return true
	}
	if !strings.HasSuffix(base, string(filepath.Separator)) {
		base += string(filepath.Separator)
	}
	return len(abs) > len(base) && strings.EqualFold(abs[:len(base)], base)
}
