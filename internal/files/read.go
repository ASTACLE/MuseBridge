package files

import (
	"context"
	"errors"
	"fmt"

	"github.com/ASTACLE/MuseBridge/internal/mcp"
)

// Measured 1MCP limits (2026-12-08, live probes against the PC):
//
//   - files_1mcp_read_text_file reads a whole text file in one call.
//     It works up to at least 1.5 MB (1,515,000 bytes, 12.6 s) and
//     fails cleanly at 2 MB with -32000 schema_budget_exceeded.
//     Reading 8 MB the same way returns -32603 and kills the files
//     backend (77 tools drop to 61 until 1MCP is restarted); reading a
//     13 MB binary the same way does the same. So the gateway never
//     asks the files backend to read more than SingleReadLimit bytes,
//     and files over that limit are refused with ErrTooLarge (HTTP 413)
//     instead of a vague 502.
//   - files_1mcp_write_file accepts about 64 KB per call (65,520 bytes
//     OK, 100 KB fails with HTTP 500 and writes nothing). Large writes
//     are chunked at WriteChunkSize, first chunk via write_file and
//     the rest via append_file (verified 192 KB byte-exact).
//   - dc_1mcp_read_file / dc_1mcp_write_file / dc_1mcp_start_search are
//     NOT usable from a session started on this PC: they fail with
//     -32000 interaction_capacity_exceeded, over loopback and over the
//     Tailscale Serve address alike, while the same client from a
//     remote tailnet node works. The gateway is files-only until 1MCP
//     fixes local dc (design doc section 3 item 12); there is no
//     chunked-read path, and content search is done gateway-side in
//     ops.go instead of dc start_search.
const (
	// SingleReadLimit is the largest file the gateway reads in one
	// files_1mcp_read_text_file call (measured: 1,515,000 bytes OK,
	// 2,097,164 fails; 1,500,000 leaves a small margin).
	SingleReadLimit = 1_500_000
	// WriteChunkSize is the largest single write chunk (measured:
	// 64 KB works, 100 KB fails; 48 KB leaves a margin).
	WriteChunkSize = 48 << 10
	// MaxRead is the design doc section 2.1 write cap (10 MiB per
	// write).
	MaxRead = 10 << 20
	// DefaultReadLimit / MaxReadLimit are the API offset/limit
	// defaults from the design doc (2 MiB default, 4 MiB max).
	DefaultReadLimit = 2 << 20
	MaxReadLimit     = 4 << 20
)

// ErrTooLarge is returned when a file is over the gateway read limit.
// The handler maps it to HTTP 413 with the limit in the message.
var ErrTooLarge = errors.New("file exceeds the 1.5 MB read limit")

// ReadResult is one GET /api/v1/read answer. Version is the
// edit_version of the whole file (not the slice).
type ReadResult struct {
	Content   []byte
	Size      int64
	Truncated bool
	Version   string
}

// ReadFile reads the byte range [offset, offset+limit) of the file at
// absPath (absolute, already guard-checked). Files up to
// SingleReadLimit are read whole through the files backend and then
// sliced; larger files are refused with ErrTooLarge because the dc
// chunked-read path is unavailable from this machine.
func ReadFile(ctx context.Context, c *mcp.Client, absPath string, offset, limit int64) (*ReadResult, error) {
	if offset < 0 {
		return nil, fmt.Errorf("offset must be >= 0")
	}
	if limit <= 0 {
		limit = DefaultReadLimit
	}
	if limit > MaxReadLimit {
		limit = MaxReadLimit
	}
	return readRange(ctx, c, absPath, offset, limit)
}

// readRange reads the byte range [offset, offset+limit) of the file at
// absPath (absolute, already guard-checked), without the API's 4 MiB
// per-call cap (internal callers pass the full file size).
func readRange(ctx context.Context, c *mcp.Client, absPath string, offset, limit int64) (*ReadResult, error) {
	if offset < 0 {
		return nil, fmt.Errorf("offset must be >= 0")
	}
	info, err := FileInfoOf(ctx, c, absPath)
	if err != nil {
		return nil, err
	}
	if offset >= info.Size {
		// Read the file anyway: the caller still needs the whole-file
		// edit_version even when the slice itself is empty.
		full, err := readFullBytes(ctx, c, absPath, info.Size)
		if err != nil {
			return nil, err
		}
		return &ReadResult{Content: []byte{}, Size: info.Size, Version: Version(full)}, nil
	}
	full, err := readFullBytes(ctx, c, absPath, info.Size)
	if err != nil {
		return nil, err
	}
	end := offset + limit
	truncated := false
	if end < info.Size {
		truncated = true
	} else if end > info.Size {
		end = info.Size
	}
	return &ReadResult{Content: full[offset:end], Size: info.Size, Truncated: truncated, Version: Version(full)}, nil
}

// readFullBytes returns the whole file content, or ErrTooLarge when
// the file is over SingleReadLimit.
func readFullBytes(ctx context.Context, c *mcp.Client, absPath string, size int64) ([]byte, error) {
	if size > SingleReadLimit {
		return nil, fmt.Errorf("%w: file is %d bytes; chunked reads are not supported yet", ErrTooLarge, size)
	}
	text, err := c.CallTool(ctx, mcp.ToolReadText, map[string]any{"path": absPath})
	if err != nil {
		return nil, mcp.Classify(err)
	}
	full := []byte(text)
	if int64(len(full)) != size {
		return nil, fmt.Errorf("1MCP returned %d bytes for a %d byte file, refusing to serve a partial read", len(full), size)
	}
	return full, nil
}

// FileInfoOf wraps files_1mcp_get_file_info with error mapping.
func FileInfoOf(ctx context.Context, c *mcp.Client, absPath string) (mcp.FileInfo, error) {
	text, err := c.CallTool(ctx, mcp.ToolGetFileInfo, map[string]any{"path": absPath})
	if err != nil {
		return mcp.FileInfo{}, mcp.Classify(err)
	}
	return mcp.ParseFileInfo(text), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
