package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ASTACLE/MuseBridge/internal/mcp"
)

// Entry is one directory entry for GET /api/v1/list.
type Entry struct {
	Name    string `json:"name"`
	Type    string `json:"type"` // "file" or "dir"
	Size    int64  `json:"size,omitempty"`
	ModTime string `json:"mtime,omitempty"`
}

var listLineRe = regexp.MustCompile(`^\[(FILE|DIR)\]\s+(.+?)(?:\s+(\d+(?:\.\d+)?\s*[KMG]?B))?$`)

// ParseList parses files_1mcp_list_directory[_with_sizes] text into
// entries. Each line is "[FILE] name" or "[DIR] name"; the _with_sizes
// variant appends a human size to file lines.
func ParseList(text string) []Entry {
	var out []Entry
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := listLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		e := Entry{Name: m[2]}
		if m[1] == "FILE" {
			e.Type = "file"
			if m[3] != "" {
				if n, ok := mcp.ParseHumanSize(m[3]); ok {
					e.Size = n
				}
			}
		} else {
			e.Type = "dir"
		}
		out = append(out, e)
	}
	return out
}

// ListDir lists the directory at absPath. With withSizes it also fills
// exact sizes and mtimes from get_file_info, one call per file entry
// (design doc section 2.1: expensive on huge directories, only use it
// when the caller really needs mtime). At most MaxListEntries entries
// are returned.
const MaxListEntries = 5000

// ListResult is one GET /api/v1/list answer.
type ListResult struct {
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

func ListDir(ctx context.Context, c *mcp.Client, absPath string, withSizes bool) (*ListResult, error) {
	tool := mcp.ToolListDir
	if withSizes {
		tool = mcp.ToolListDirSizes
	}
	text, err := c.CallTool(ctx, tool, map[string]any{"path": absPath})
	if err != nil {
		return nil, mcp.Classify(err)
	}
	entries := ParseList(text)
	truncated := false
	if len(entries) > MaxListEntries {
		entries = entries[:MaxListEntries]
		truncated = true
	}
	if withSizes {
		for i, e := range entries {
			if e.Type != "file" {
				continue
			}
			fi, err := FileInfoOf(ctx, c, joinAbs(absPath, e.Name))
			if err != nil {
				continue // keep the approximate size, skip the mtime
			}
			entries[i].Size = fi.Size
			if fi.HasModified {
				entries[i].ModTime = fi.Modified.Format("2006-01-02T15:04:05Z07:00")
			}
		}
	}
	return &ListResult{Entries: entries, Truncated: truncated}, nil
}

func joinAbs(dir, name string) string {
	if strings.HasSuffix(dir, `\`) {
		return dir + name
	}
	return dir + `\` + name
}

// WriteFile writes content to absPath (absolute, already guard-checked)
// with optimistic locking: if ifVersion is set, the current content
// hash must match it or the write is refused with ErrVersionConflict.
// Content up to WriteChunkSize goes in one files_1mcp_write_file call;
// larger content is written as 48 KB chunks (first chunk via
// write_file, the rest via files_1mcp_append_file), split on UTF-8
// rune boundaries. After writing, the size is verified, and files up
// to 1.5 MB are read back and hash-compared.
var ErrVersionConflict = fmt.Errorf("edit_version conflict")

func WriteFile(ctx context.Context, c *mcp.Client, absPath string, content []byte, ifVersion string) (string, error) {
	if len(content) > MaxRead {
		return "", fmt.Errorf("content is %d bytes, over the %d byte write cap", len(content), MaxRead)
	}
	if ifVersion != "" {
		full, err := readWhole(ctx, c, absPath)
		if err != nil {
			return "", err
		}
		if Version(full) != ifVersion {
			return "", ErrVersionConflict
		}
	}
	if err := writeChunks(ctx, c, absPath, content); err != nil {
		return "", err
	}
	// Verify: size must match, and small files are read back and
	// hash-compared so a silent short write cannot pass.
	fi, err := FileInfoOf(ctx, c, absPath)
	if err != nil {
		return "", err
	}
	if fi.Size != int64(len(content)) {
		return "", fmt.Errorf("write verification failed: file is %d bytes, expected %d", fi.Size, len(content))
	}
	if len(content) <= SingleReadLimit {
		back, err := readWhole(ctx, c, absPath)
		if err != nil {
			return "", err
		}
		if Version(back) != Version(content) {
			return "", fmt.Errorf("write verification failed: content read back does not match what was written")
		}
	}
	return Version(content), nil
}

// readWhole reads an entire file (it must fit the gateway read cap).
func readWhole(ctx context.Context, c *mcp.Client, absPath string) ([]byte, error) {
	info, err := FileInfoOf(ctx, c, absPath)
	if err != nil {
		return nil, err
	}
	r, err := readRange(ctx, c, absPath, 0, info.Size)
	if err != nil {
		return nil, err
	}
	return r.Content, nil
}

func writeChunks(ctx context.Context, c *mcp.Client, absPath string, content []byte) error {
	if len(content) <= WriteChunkSize {
		_, err := c.CallTool(ctx, mcp.ToolWriteFile, map[string]any{
			"path": absPath, "content": string(content),
		})
		return mcp.Classify(err)
	}
	chunks := splitRunes(content, WriteChunkSize)
	for i, ch := range chunks {
		tool := mcp.ToolWriteFile
		if i > 0 {
			tool = mcp.ToolAppendFile
		}
		_, err := c.CallTool(ctx, tool, map[string]any{
			"path": absPath, "content": string(ch),
		})
		if err != nil {
			return mcp.Classify(err)
		}
	}
	return nil
}

// splitRunes cuts b into pieces of at most n bytes, never splitting a
// UTF-8 rune.
func splitRunes(b []byte, n int) [][]byte {
	var out [][]byte
	for len(b) > 0 {
		if len(b) <= n {
			out = append(out, b)
			break
		}
		cut := n
		for cut > 0 && b[cut]&0xC0 == 0x80 {
			cut--
		}
		out = append(out, b[:cut])
		b = b[cut:]
	}
	return out
}

// Mkdir creates the directory at absPath (parents included, idempotent:
// an existing directory succeeds silently).
func Mkdir(ctx context.Context, c *mcp.Client, absPath string) error {
	_, err := c.CallTool(ctx, mcp.ToolCreateDir, map[string]any{"path": absPath})
	return mcp.Classify(err)
}

// SearchResult is one GET/POST /api/v1/search hit.
type SearchResult struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Size    int64  `json:"size,omitempty"`
	ModTime string `json:"mtime,omitempty"`
}

// ErrSearchIncomplete marks a search cut short by its context
// (budget timeout or caller gone): the returned results are the
// partial hits found so far, not a complete scan. Callers must
// surface that instead of presenting them as complete.
var ErrSearchIncomplete = errors.New("search incomplete")

// SearchName finds files and directories by name under absPath.
// It walks the tree gateway-side instead of files_1mcp_search_files:
// that tool stops after visiting 100,000 entries under the whole
// root ("search_files stopped after visiting 100000 entries ..."),
// so it cannot search the root at all. fragment is a plain name
// fragment ("report", matched case-insensitively against the file
// name) or a glob ("*.go", "**/*.go", matched against the name or
// the path relative to absPath).
func SearchName(ctx context.Context, c *mcp.Client, absPath, fragment string, extensions []string, limit int) ([]SearchResult, error) {
	ctx = mcp.WithLowPriority(ctx)
	var out []SearchResult
	err := walkTree(ctx, c, absPath, "", 0, func(rel, path string, isDir bool) bool {
		if !matchName(rel, fragment) {
			return true
		}
		if len(extensions) > 0 {
			matched := false
			for _, ext := range extensions {
				if strings.HasSuffix(strings.ToLower(path), strings.ToLower(ext)) {
					matched = true
					break
				}
			}
			if !matched {
				return true
			}
		}
		out = append(out, SearchResult{Path: path, Name: baseName(path)})
		return len(out) < limit
	})
	if err != nil && !errors.Is(err, errStop) {
		if ctx.Err() != nil {
			return out, fmt.Errorf("%w: %w", ErrSearchIncomplete, ctx.Err())
		}
		return nil, err
	}
	if ctx.Err() == nil {
		fillSizes(ctx, c, out)
	}
	return out, nil
}

// matchName tests one entry against a name fragment or glob. rel is
// the path relative to the search root with "/" separators.
func matchName(rel, fragment string) bool {
	name := baseName(rel)
	if !strings.ContainsAny(fragment, "*?[") {
		return strings.Contains(strings.ToLower(name), strings.ToLower(fragment))
	}
	pat := fragment
	for strings.HasPrefix(pat, "**/") {
		pat = pat[3:]
	}
	if ok, _ := path.Match(pat, name); ok {
		return true
	}
	if ok, _ := path.Match(pat, strings.ReplaceAll(rel, `\`, "/")); ok {
		return true
	}
	return false
}

// looksBinary sniffs content that slipped past the extension list:
// a NUL byte or invalid UTF-8 means binary, not text.
func looksBinary(content []byte) bool {
	if bytes.IndexByte(content, 0) >= 0 {
		return true
	}
	return !utf8.Valid(content)
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// SearchContent finds files whose contents contain pattern under
// absPath, gateway-side: it walks the tree with list_directory,
// skips files over the 1.5 MB read limit and binary files, reads the
// rest whole through the files backend and matches in Go
// (case-insensitive substring). This replaces dc_1mcp_start_search,
// which is unusable from a session started on this PC (design doc
// section 3 item 12). It is slower than a native search and scans
// the whole scoped tree when there is no match, but the results are
// exact: every returned file really contains the pattern. Callers
// should scope absPath to one project directory: a whole-root content
// search measured over 16 minutes without finishing on 2026-12-08.
func SearchContent(ctx context.Context, c *mcp.Client, absPath, pattern string, limit int) ([]SearchResult, error) {
	ctx = mcp.WithLowPriority(ctx)
	needle := strings.ToLower(pattern)
	var out []SearchResult
	var fatalErr error
	err := walkTree(ctx, c, absPath, "", 0, func(rel, path string, isDir bool) bool {
		if isDir {
			return true
		}
		// The extension allowlist decides BEFORE any 1MCP call: a
		// binary read can kill the files backend, and sniffing
		// after the read is too late.
		if !isTextFile(path) {
			return true
		}
		fi, err := FileInfoOf(ctx, c, path)
		if err != nil {
			if errors.Is(err, mcp.ErrServiceDown) {
				fatalErr = err
				return false
			}
			return true
		}
		if fi.Size > SingleReadLimit {
			return true
		}
		full, err := readFullBytes(ctx, c, path, fi.Size)
		if err != nil {
			if errors.Is(err, mcp.ErrServiceDown) {
				fatalErr = err
				return false
			}
			return true // unreadable (gone, locked, over budget): skip
		}
		if looksBinary(full) {
			return true
		}
		if !strings.Contains(strings.ToLower(string(full)), needle) {
			return true
		}
		out = append(out, SearchResult{
			Path: path,
			Name: baseName(path),
			Size: fi.Size,
		})
		if fi.HasModified {
			out[len(out)-1].ModTime = fi.Modified.Format("2006-01-02T15:04:05Z07:00")
		}
		return len(out) < limit
	})
	if fatalErr != nil {
		return nil, fatalErr
	}
	if err != nil && !errors.Is(err, errStop) {
		if ctx.Err() != nil {
			return out, fmt.Errorf("%w: %w", ErrSearchIncomplete, ctx.Err())
		}
		return nil, err
	}
	return out, nil
}

// skipDirs are never descended into by search: generated, dependency
// and VCS trees that would drown a whole-root search (the files
// search tool already gives up after 100,000 visited entries, and
// these dirs hold most of them). A search is for source and documents,
// not for generated output.
var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true,
	".venv": true, "venv": true, "__pycache__": true,
}

// errStop ends a walk early (limit reached); it is not an error to
// the caller.
var errStop = fmt.Errorf("walk stopped")

// walkTree calls fn for every entry under absPath, depth-first; rel
// is the path relative to absPath with "/" separators. fn returns
// false to stop the walk early. A directory that cannot be listed is
// skipped, not fatal; only the top-level list failure is returned.
// Depth is capped so a symlink cycle cannot loop forever (the files
// backend already refuses to follow links out of the allowed
// directory).
func walkTree(ctx context.Context, c *mcp.Client, absPath, prefix string, depth int, fn func(rel, path string, isDir bool) bool) error {
	// A cancelled/timed-out search stops now. Without this check the
	// walk kept recursing the whole tree after cancellation (every
	// list failing fast and being skipped), still flooding the
	// serialized MCP client long after the caller gave up.
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > 32 {
		return nil
	}
	res, err := ListDir(ctx, c, absPath, false)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A dead files backend must abort the search: silently
		// returning the partial results would present them as
		// complete. Any other list failure just skips that subtree.
		if errors.Is(err, mcp.ErrServiceDown) {
			return err
		}
		if depth == 0 {
			return err
		}
		return nil
	}
	for _, e := range res.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		child := joinAbs(absPath, e.Name)
		rel := prefix + e.Name
		if e.Type == "dir" {
			if skipDirs[e.Name] {
				continue
			}
			if !fn(rel, child, true) {
				return errStop
			}
			if err := walkTree(ctx, c, child, rel+"/", depth+1, fn); err != nil {
				return err
			}
			continue
		}
		if !fn(rel, child, false) {
			return errStop
		}
	}
	return nil
}

// fillSizes adds exact sizes and mtimes to search results, best effort
// (a result keeps its path/name when the info call fails).
func fillSizes(ctx context.Context, c *mcp.Client, out []SearchResult) {
	for i, r := range out {
		fi, err := FileInfoOf(ctx, c, r.Path)
		if err != nil {
			continue
		}
		out[i].Size = fi.Size
		if fi.HasModified {
			out[i].ModTime = fi.Modified.Format("2006-01-02T15:04:05Z07:00")
		}
	}
}

// ParseInt is a small helper kept here for the handlers' query parsing.
func ParseInt(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// AppendFile appends one chunk to an existing file (chunked-write
// resume path) and returns the new total size.
func AppendFile(ctx context.Context, c *mcp.Client, absPath string, content []byte) (int64, error) {
	if _, err := c.CallTool(ctx, mcp.ToolAppendFile, map[string]any{
		"path": absPath, "content": string(content),
	}); err != nil {
		return 0, mcp.Classify(err)
	}
	fi, err := FileInfoOf(ctx, c, absPath)
	if err != nil {
		return 0, err
	}
	return fi.Size, nil
}
