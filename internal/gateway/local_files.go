package gateway

import (
	"net/http"
	"strconv"

	"github.com/ASTACLE/MuseBridge/internal/files"
)

func (s *Server) defaultRoot() string {
	if _, ok := s.roots.Dir("muse"); ok {
		return "muse"
	}
	if aliases := s.roots.Aliases(); len(aliases) > 0 {
		return aliases[0]
	}
	return "muse"
}

// localFilesListHandler answers GET /local/v1/files/list?root&path:
// the directory listing for the file browser. The path goes
// through the guard (inside the root, no escape); there is no
// token scope to check, because the local UI is trusted.
func (s *Server) localFilesListHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	root := r.URL.Query().Get("root")
	if root == "" {
		root = s.defaultRoot()
	}
	abs, err := s.parseRootPath(root, r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, err)
		return
	}
	withSizes := r.URL.Query().Get("with_sizes") == "1" || r.URL.Query().Get("with_sizes") == "true"
	res, err := files.ListDir(r.Context(), s.mcp, abs, withSizes)
	if err != nil {
		writeError(w, err)
		return
	}
	if res.Entries == nil {
		res.Entries = []files.Entry{}
	}
	writeJSON(w, http.StatusOK, res)
}

// localFilesReadHandler answers GET /local/v1/files/read?root&path:
// one text file's content for the file browser (same 1.5 MB read
// limit as the Muse-facing read; raw binary reads stay unsupported).
func (s *Server) localFilesReadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if r.URL.Query().Get("raw") == "1" {
		writeAPIError(w, http.StatusNotImplemented, "raw binary read is not supported in this version")
		return
	}
	root := r.URL.Query().Get("root")
	if root == "" {
		root = s.defaultRoot()
	}
	abs, err := s.parseRootPath(root, r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, err)
		return
	}
	offset := parseIntQuery(r, "offset", 0)
	limit := parseIntQuery(r, "limit", 0)
	res, err := files.ReadFile(r.Context(), s.mcp, abs, offset, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"content":      string(res.Content),
		"edit_version": res.Version,
		"size":         res.Size,
		"truncated":    res.Truncated,
	})
}

// localFilesSearchHandler answers POST /local/v1/files/search: name
// or content search inside one (sub-)directory, with the same
// paging as the Muse-facing search. Callers scope the search to
// one project directory; a whole-root content search is too slow
// to use.
func (s *Server) localFilesSearchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req searchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Root == "" {
		req.Root = s.defaultRoot()
	}
	abs, err := s.parseRootPath(req.Root, req.Path)
	if err != nil {
		writeError(w, err)
		return
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	offset := 0
	if req.Cursor != "" {
		n, err := strconv.Atoi(req.Cursor)
		if err != nil || n < 0 {
			writeAPIError(w, http.StatusBadRequest, "bad cursor")
			return
		}
		offset = n
	}
	mode := req.Mode
	if mode == "" {
		mode = "name"
	}
	var results []files.SearchResult
	switch mode {
	case "name":
		if req.Name == "" {
			writeAPIError(w, http.StatusBadRequest, "name is required for name search")
			return
		}
		results, err = files.SearchName(r.Context(), s.mcp, abs, req.Name, req.Extensions, offset+limit+1)
		if err != nil {
			writeError(w, err)
			return
		}
	case "content":
		if req.Name == "" {
			writeAPIError(w, http.StatusBadRequest, "name (the content pattern) is required for content search")
			return
		}
		results, err = files.SearchContent(r.Context(), s.mcp, abs, req.Name, offset+limit+1)
		if err != nil {
			writeError(w, err)
			return
		}
	default:
		writeAPIError(w, http.StatusBadRequest, "mode must be name or content")
		return
	}
	var page []files.SearchResult
	nextCursor := ""
	if len(results) > offset+limit {
		page = results[offset : offset+limit]
		nextCursor = strconv.Itoa(offset + limit)
	} else if offset < len(results) {
		page = results[offset:]
	} else {
		page = []files.SearchResult{}
	}
	if page == nil {
		page = []files.SearchResult{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": page, "cursor": nextCursor,
	})
}

// toolGroup sorts a 1MCP tool name into its backend group by prefix
// (the tools/list answer carries no group field).
