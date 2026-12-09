package files

import "strings"

// textExts is the allowlist for content search: only files with one
// of these extensions are ever read. The 1MCP files backend CRASHES
// (77 tools drop to 61, needs a restart) when asked to read binary
// content as text — a 1 MiB Chrome Crashpad .pma file did exactly
// that on 2026-12-08 — so the gateway must decide "text" BEFORE
// reading, from the name alone. A blocklist cannot do that: binary
// files with an unknown or missing extension (extension caches,
// .pma, extensionless blobs) slip through and kill the backend.
// Sniffing after the read is too late. Files outside this list are
// skipped without any 1MCP call.
var textExts = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".rst": true, ".text": true,
	".go": true, ".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true,
	".json": true, ".jsonc": true, ".ps1": true, ".psm1": true, ".py": true,
	".html": true, ".htm": true, ".css": true, ".scss": true, ".xml": true,
	".yaml": true, ".yml": true, ".toml": true, ".ini": true, ".cfg": true,
	".conf": true, ".log": true, ".csv": true, ".tsv": true,
	".java": true, ".c": true, ".h": true, ".cpp": true, ".cc": true, ".hpp": true,
	".rs": true, ".sh": true, ".bash": true, ".bat": true, ".cmd": true, ".vbs": true,
	".cs": true, ".vue": true, ".svelte": true, ".sql": true, ".gradle": true,
	".properties": true, ".env": true, ".lock": true, ".mod": true, ".sum": true,
	".proto": true, ".lua": true, ".rb": true, ".php": true, ".pl": true,
	".r": true, ".swift": true, ".kt": true, ".kts": true, ".scala": true,
	".clj": true, ".ex": true, ".exs": true, ".erl": true, ".hrl": true,
	".ml": true, ".hs": true, ".elm": true, ".groovy": true, ".tf": true,
	".hcl": true, ".nix": true, ".vim": true, ".el": true, ".lisp": true,
	".asm": true, ".s": true, ".pas": true, ".d": true, ".nim": true, ".zig": true,
	".v": true, ".graphql": true, ".gql": true, ".svg": true, ".xsl": true,
	".dtd": true, ".rss": true, ".atom": true, ".plist": true, ".reg": true,
	".inf": true, ".diff": true, ".patch": true, ".srt": true, ".vtt": true,
	".adoc": true, ".asciidoc": true, ".org": true, ".tex": true, ".bib": true,
}

// textNames are extensionless files that are text by name.
var textNames = map[string]bool{
	"license": true, "readme": true, "makefile": true, "dockerfile": true,
	"changelog": true, "authors": true, "contributors": true, "notice": true,
	"copying": true, "version": true, "manifest": true, ".gitignore": true,
	".dockerignore": true, ".env": true, "go.mod": true, "go.sum": true,
}

// isTextFile decides from the name alone whether a file may be read
// for content search. Anything else is skipped without a 1MCP call.
func isTextFile(name string) bool {
	base := strings.ToLower(baseName(name))
	if textNames[base] {
		return true
	}
	i := strings.LastIndexByte(base, '.')
	if i < 0 {
		return false
	}
	return textExts[base[i:]]
}
