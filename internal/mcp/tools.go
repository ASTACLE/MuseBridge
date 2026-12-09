package mcp

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Tool names the gateway uses (design doc section 2.1). All of them
// are the files_* tools of the secure-filesystem backend inside 1MCP,
// scoped to the allowed directory (D:\Workspace\Muse) by 1MCP itself.
// The dc_* tools (Desktop Commander backend) are NOT usable from a
// session started on this PC: they fail with -32000
// interaction_capacity_exceeded, over loopback and over the Tailscale
// Serve address alike (design doc section 3 item 12). Step 6 (exec)
// does not call them either: the gateway starts the launcher
// directly, so the two process tools below are named here only as
// documentation of what 1MCP offers, and no gateway code calls them.
const (
	ToolListDir         = "files_1mcp_list_directory"
	ToolListDirSizes    = "files_1mcp_list_directory_with_sizes"
	ToolReadText        = "files_1mcp_read_text_file"
	ToolWriteFile       = "files_1mcp_write_file"
	ToolAppendFile      = "files_1mcp_append_file"
	ToolCreateDir       = "files_1mcp_create_directory"
	ToolGetFileInfo     = "files_1mcp_get_file_info"
	ToolListAllowedDirs = "files_1mcp_list_allowed_directories"
	// Step 6 (exec) does not call them either: the gateway starts
	// the launcher directly, so they are documented here
	// only, and no gateway code calls them.
	ToolDCStartProcess   = "dc_1mcp_start_process"
	ToolDCReadProcessOut = "dc_1mcp_read_process_output"
)

// ErrNotFound, ErrOutsideAllowed and ErrServiceDown classify 1MCP
// failures so the gateway can map them to the right HTTP status.
var (
	ErrNotFound       = errors.New("not found")
	ErrOutsideAllowed = errors.New("path outside allowed directories")
	ErrServiceDown    = errors.New("1MCP service unavailable")
)

// Classify turns a 1MCP tool failure into one of the errors above, or
// leaves it as a generic error (mapped to 502 by the gateway).
// schema_budget_exceeded is deliberately NOT ErrServiceDown: it is a
// per-call size failure and the backend survives it (a content search
// keeps going past such a file), while gateway_internal_error /
// -32603 mean the files backend is dead and the caller must abort
// rather than return partial results.
func Classify(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Access denied - path outside allowed directories"),
		strings.Contains(msg, "Path not allowed"):
		return fmt.Errorf("%w: %s", ErrOutsideAllowed, truncate(msg, 200))
	case strings.Contains(msg, "ENOENT"),
		strings.Contains(msg, "no such file or directory"):
		return fmt.Errorf("%w: %s", ErrNotFound, truncate(msg, 200))
	case strings.Contains(msg, "gateway_internal_error"),
		strings.Contains(msg, "code -32603"),
		strings.Contains(msg, "HTTP 500"), strings.Contains(msg, "HTTP 502"),
		strings.Contains(msg, "connection refused"):
		return fmt.Errorf("%w: %s", ErrServiceDown, truncate(msg, 200))
	default:
		return err
	}
}

// FileInfo is the parsed result of files_1mcp_get_file_info.
// The tool answers in plain text: "size: 1907 | created: ... |
// modified: ... | accessed: ... | isDirectory: false | isFile: true |
// permissions: 666 | hardLinks: 1". Dates look like
// "Tue Dec 08 2026 04:58:51 GMT+0800 (ä¸­å½æ åæ¶é´)".
type FileInfo struct {
	Size        int64
	Modified    time.Time
	IsDir       bool
	IsFile      bool
	HasModified bool
}

var (
	sizeRe     = regexp.MustCompile(`size:\s*(\d+)`)
	modifiedRe = regexp.MustCompile(`modified:\s*([^|]+)`)
	isDirRe    = regexp.MustCompile(`isDirectory:\s*(true|false)`)
	isFileRe   = regexp.MustCompile(`isFile:\s*(true|false)`)
)

// ParseFileInfo parses get_file_info text. Missing fields stay zero.
func ParseFileInfo(text string) FileInfo {
	var fi FileInfo
	if m := sizeRe.FindStringSubmatch(text); m != nil {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			fi.Size = n
		}
	}
	if m := modifiedRe.FindStringSubmatch(text); m != nil {
		fi.Modified, fi.HasModified = parseMCPDate(strings.TrimSpace(m[1]))
	}
	if m := isDirRe.FindStringSubmatch(text); m != nil {
		fi.IsDir = m[1] == "true"
	}
	if m := isFileRe.FindStringSubmatch(text); m != nil {
		fi.IsFile = m[1] == "true"
	}
	return fi
}

// parseMCPDate parses "Tue Dec 08 2026 04:58:51 GMT+0800 (â¦)", ignoring
// the parenthetical zone name.
func parseMCPDate(s string) (time.Time, bool) {
	if i := strings.Index(s, " ("); i >= 0 {
		s = s[:i]
	}
	t, err := time.Parse("Mon Jan 02 2006 15:04:05 GMT-0700", s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// ParseHumanSize parses the sizes list_directory_with_sizes prints:
// "279 B", "1.05 KB", "13.40 MB". It is approximate by construction
// (two decimals); the gateway takes exact sizes from get_file_info.
func ParseHumanSize(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	parts := strings.Fields(s)
	if len(parts) != 2 {
		return 0, false
	}
	n, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return 0, false
	}
	mult := map[string]float64{"B": 1, "KB": 1024, "MB": 1024 * 1024, "GB": 1024 * 1024 * 1024}
	m, ok := mult[parts[1]]
	if !ok {
		return 0, false
	}
	return int64(n * m), true
}
