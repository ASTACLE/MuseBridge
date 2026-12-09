package files

import (
	"context"
	"strings"

	"github.com/ASTACLE/MuseBridge/internal/mcp"
)

// AllowedDirs asks 1MCP which directories its files backend may touch
// (design doc section 3.7: the gateway only offers roots 1MCP can
// actually serve). It answers in text: "Allowed directories:" followed
// by one directory per line.
func AllowedDirs(ctx context.Context, c *mcp.Client) ([]string, error) {
	text, err := c.CallTool(ctx, mcp.ToolListAllowedDirs, map[string]any{})
	if err != nil {
		return nil, mcp.Classify(err)
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Allowed directories") {
			continue
		}
		out = append(out, line)
	}
	return out, nil
}

// RootAllowed reports whether dir (or one of its parents) is inside
// any of the allowed directories, comparing case-insensitively.
func RootAllowed(dir string, allowed []string) bool {
	dir = strings.ToLower(strings.TrimRight(dir, `\`))
	for _, a := range allowed {
		a = strings.ToLower(strings.TrimRight(strings.TrimSpace(a), `\`))
		if dir == a || strings.HasPrefix(dir, a+`\`) {
			return true
		}
	}
	return false
}
