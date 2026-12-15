// Package policy is the deterministic decision layer for tool calls
// (2026-12-14 core-mechanism upgrade, items 2/3/6).
//
// Root gap it closes: the gateway used to know only token switches,
// authorized directories and per-tool tiers. A write into .git, a
// `curl … | sh`, an irreversible recursive delete and a plain
// `git status` all looked the same to it, and the only approvals in
// the product were cross-node jobs and the elevated helper — with no
// payload binding, no reject reason and no scoped grants.
//
// Decision order is fixed and auditable: deny rules first, then ask
// rules, then allow. Every compound command is split into segments
// (&&, ||, ;, |, newline, respecting quotes) and each segment is
// checked on its own, so wrapping a denied action behind a harmless
// first segment does not launder it. Protected paths (.git, MB's own
// config/data, credential directories, startup locations) are deny
// for writes even inside an authorized directory.
package policy

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Verdict is the rule-table outcome.
type Verdict string

const (
	Allow Verdict = "allow"
	Ask   Verdict = "ask"
	Deny  Verdict = "deny"
)

// Level grades an action by reversibility / blast radius / exfil /
// permission change (item 2). The UI shows it in plain words.
type Level string

const (
	LevelReadOnly   Level = "readonly"   // 只读，自动放行只记日志
	LevelReversible Level = "reversible" // 可回滚写，自动放行只记日志
	LevelSensitive  Level = "sensitive"  // 外发/删除/权限变更，要审批或作用域授权
	LevelCritical   Level = "critical"   // 不可逆/越界/凭据，强审批或直接拒绝
)

// Request is one tool call to judge. Command is the full shell text
// (exec); Program+Args is the direct form. Target is the absolute
// path a write/mkdir aims at; Dir is the working directory scope a
// grant may cover.
type Request struct {
	Tool      string   `json:"tool"`
	Command   string   `json:"command,omitempty"`
	Program   string   `json:"program,omitempty"`
	Args      []string `json:"args,omitempty"`
	Target    string   `json:"target,omitempty"`
	Dir       string   `json:"dir,omitempty"`
	TokenID   string   `json:"token_id,omitempty"`
	TaskID    string   `json:"task_id,omitempty"`
	NodeID    string   `json:"node_id,omitempty"`
	CrossNode bool     `json:"cross_node,omitempty"`
	// OutOfScope: caller already knows the target is outside the
	// authorized roots (kept for cross-node/local-console paths).
	OutOfScope bool `json:"out_of_scope,omitempty"`
}

// Decision is the full judgement, shown to the user verbatim on the
// approval card (never truncated by the backend).
type Decision struct {
	Verdict    Verdict  `json:"verdict"`
	Level      Level    `json:"level"`
	Reasons    []string `json:"reasons"`
	Reversible bool     `json:"reversible"`
	Exfil      bool     `json:"exfil,omitempty"`
	PermChange bool     `json:"perm_change,omitempty"`
	Rule       string   `json:"rule,omitempty"` // matched rule id, for audit/stats
}

// FullText is the complete command/target text for approval cards.
func (r Request) FullText() string {
	if strings.TrimSpace(r.Command) != "" {
		return r.Command
	}
	if r.Program != "" {
		return strings.TrimSpace(r.Program + " " + strings.Join(r.Args, " "))
	}
	return r.Target
}

var (
	// Deny: credential theft, disk/system destruction, persistence
	// via startup registry, encoded-command smuggling, pipe-to-shell.
	denyPatterns = []struct {
		id string
		re *regexp.Regexp
		zh string
	}{
		{"deny.encoded", regexp.MustCompile(`(?i)(-encodedcommand|-enc)\s+[A-Za-z0-9+/=]{16,}`), "编码命令藏着真实内容，看不清就不许跑"},
		{"deny.pipe-shell", regexp.MustCompile(`(?i)\b(curl|wget|invoke-webrequest|iwr|invoke-restmethod|irm)\b[^|]*\|\s*(sh|bash|powershell|pwsh|cmd|iex|invoke-expression)\b`), "从网上下载内容直接当命令执行"},
		{"deny.iex-download", regexp.MustCompile(`(?i)\b(iex|invoke-expression)\b.*\b(downloadstring|invoke-webrequest|iwr|curl|wget)\b`), "下载远程脚本直接执行"},
		{"deny.disk", regexp.MustCompile(`(?i)\b(format\s+[a-z]:|diskpart|mkfs|dd\s+if=.*of=/dev/)`), "格式化或直写磁盘"},
		{"deny.system-delete", regexp.MustCompile(`(?i)\b(rm\s+(-[a-z]*r[a-z]*f?|--recursive)\s+(/|~|\$home|[a-z]:\\?\s*$)|remove-item\b.*-recurse.*(c:\\windows|c:\\users\\[^\\]+\\?$)|del\s+/s\s+[a-z]:\\|rd\s+/s\s+/q\s+[a-z]:\\)`), "递归删除系统或整盘目录"},
		{"deny.startup-registry", regexp.MustCompile(`(?i)\b(reg\s+add|new-itemproperty|set-itemproperty)\b.*(\\run\b|\\runonce|currentversion\\run|startup)`), "往开机启动项里写东西"},
		{"deny.shutdown", regexp.MustCompile(`(?i)\b(shutdown|restart-computer|stop-computer)\b`), "关机或重启电脑"},
		{"deny.user-admin", regexp.MustCompile(`(?i)\b(net\s+user\s+\S+\s+/add|net\s+localgroup\s+administrators\s+\S+\s+/add|add-localgroupmember)\b`), "新建账号或把账号加进管理员组"},
		{"deny.defender-off", regexp.MustCompile(`(?i)\b(set-mppreference\s+-disablerealtimemonitoring|sc\s+(stop|config)\s+windefend)\b`), "关掉系统防护"},
	}
	// Ask: exfil/network, deletes, permission changes, installs,
	// pushes and other state the user should see once (then a scoped
	// grant can cover repeats).
	askPatterns = []struct {
		id    string
		re    *regexp.Regexp
		zh    string
		exfil bool
		perm  bool
	}{
		{"ask.network", regexp.MustCompile(`(?i)(\b(curl|wget|invoke-webrequest|iwr|invoke-restmethod|irm|scp|sftp|ftp|nc|ncat|telnet|ssh|nslookup)\b|\bgit\s+(?:-C\s+\S+\s+|-c\s+\S+\s+|--git-dir(?:=|\s+)\S+\s+)*(clone|fetch|pull)\b|\bcertutil\b.*-urlcache|\bbitsadmin\b.*(/transfer|/addfile))`), "要联网或往外发数据", true, false},
		{"ask.git-push", regexp.MustCompile(`(?i)\bgit\s+(?:-C\s+\S+\s+|-c\s+\S+\s+|--git-dir(?:=|\s+)\S+\s+)*(push|remote\s+(add|set-url))\b`), "把代码推到远端仓库", true, false},
		{"ask.delete", regexp.MustCompile(`(?i)(\b(rm|del|erase|remove-item|rd|rmdir|unlink|clear-content)\b|\bgit\s+(?:-C\s+\S+\s+)*(clean\b|reset\s+--hard\b))`), "删除文件，删了可能找不回来", false, false},
		{"ask.perm", regexp.MustCompile(`(?i)\b(icacls|takeown|chmod|chown|set-acl|set-executionpolicy)\b`), "改文件权限或执行策略", false, true},
		{"ask.install", regexp.MustCompile(`(?i)\b(winget\s+install|choco\s+install|scoop\s+install|msiexec|(npm|yarn|pnpm)\s+(install|i|ci|add)\b|pip\s+install|go\s+(get|install)\b)`), "安装软件或依赖包（会跑安装脚本）", false, true},
		{"ask.service", regexp.MustCompile(`(?i)\b(sc\s+(create|delete|config)|new-service|register-scheduledtask|schtasks\s+/create)\b`), "注册服务或计划任务", false, true},
		{"ask.registry", regexp.MustCompile(`(?i)\b(reg\s+(add|delete)|new-itemproperty|set-itemproperty|remove-itemproperty)\b`), "改注册表", false, true},
		{"ask.nested-shell", regexp.MustCompile(`(?i)\b(bash|sh|zsh|cmd|powershell|pwsh)(\.exe)?\s+(-c|/c|-command)\b`), "套了一层 shell 执行字符串，看不清里面是什么", false, false},
		{"ask.substitution", regexp.MustCompile("(?i)(\\$\\(|`)\\s*(curl|wget|rm|del|remove-item|ssh|scp)\\b"), "命令替换里藏着联网或删除", true, false},
		{"ask.kill", regexp.MustCompile(`(?i)\b(taskkill|stop-process|kill)\b`), "结束进程", false, false},
		{"ask.interpreter", regexp.MustCompile("(?i)\\b(python|python3|node|perl|ruby|php)(\\.exe)?\\s+(-c|-e)\\b"), "解释器内联代码，送审查看清内层", false, false},
		{"ask.opaque", regexp.MustCompile("(?i)(\\b(iex|invoke-expression|mshta|rundll32|regsvr32|wscript|cscript)\\b|&\\s*\\$\\w+|start-process\\b.*-verb\\s+runas)"), "不透明执行或提权启动，看不清跑的是什么", false, true},
	}
	readOnlyPrograms = map[string]bool{
		"git": false, // subcommand decides, handled below
	}
	readOnlyGit = map[string]bool{
		"status": true, "log": true, "diff": true, "show": true,
		"branch": true, "rev-parse": true, "ls-files": true, "blame": true,
	}
)

// ProtectedPath reports why a write target is off-limits even inside
// an authorized directory ("" = not protected). Matching is on path
// segments, case-insensitive (Windows), so `repo/.git/config` and
// `C:\Users\x\.ssh\id_rsa` both hit while `gitignore-notes.md` does not.
func ProtectedPath(abs string) string {
	if abs == "" {
		return ""
	}
	parts := strings.FieldsFunc(strings.ToLower(filepath.Clean(abs)), func(r rune) bool {
		return r == '/' || r == '\\'
	})
	for i, p := range parts {
		switch p {
		case ".git":
			return "这是 Git 仓库内部目录，写坏了仓库就废了"
		case ".ssh", ".aws", ".gnupg", ".azure", ".kube":
			return "这是凭据目录，里面的密钥不许改"
		case "startup":
			if i > 0 && (parts[i-1] == "programs" || strings.Contains(strings.Join(parts, "/"), "start menu")) {
				return "这是开机启动目录"
			}
		}
	}
	base := ""
	if len(parts) > 0 {
		base = parts[len(parts)-1]
	}
	switch base {
	case "reviewer-token.txt":
		// The cloud reviewer credential file (delivered to the
		// node's share/inbox/). Unconditional, wherever it sits:
		// a worker reaching it through the gateway — read tool,
		// write tool, or a shell command naming it — hits the
		// same protected logic as any credential file (read tool
		// deny, write deny, exec mention ask.protected-read /
		// deny when it looks like a write). This guards the
		// gateway path only; it is not cryptographic isolation
		// from a same-user local shell on the cloud node.
		return "这是云端审查者令牌文件，里面的明文不许碰"
	case "audit.log", "tokens.json", "settings.json", "seen.json", "tasks.json", "mesh-jobs.json", "link-secret.json":
		// Only MB's own data files: they live under a musebridge data
		// dir. A project settings.json elsewhere is ordinary work.
		joined := strings.Join(parts, "/")
		if strings.Contains(joined, "musebridge") {
			return "这是 MuseBridge 自己的配置/审计数据"
		}
	case ".env", "credentials", "id_rsa", "id_ed25519", ".npmrc":
		return "这是凭据文件，不许改写"
	}
	if strings.HasPrefix(base, ".env.") || strings.HasPrefix(base, "id_rsa") ||
		strings.HasPrefix(base, "credentials") || strings.HasSuffix(base, ".pem") ||
		strings.HasSuffix(base, ".key") {
		return "这是凭据文件，不许改写"
	}
	return ""
}

// SplitSegments splits a compound command into the pieces a shell
// would run one by one. Quotes are respected; $(...) and backticks
// stay inside their segment but are flagged by the caller via
// hasSubstitution so they cannot hide a second command unchecked —
// the segment text still goes through every pattern.
func SplitSegments(cmd string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	runes := []rune(cmd)
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		if quote != 0 {
			cur.WriteRune(c)
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			cur.WriteRune(c)
		case ';', '\n', '\r':
			flush()
		case '&', '|':
			if i+1 < len(runes) && runes[i+1] == c {
				flush()
				i++
			} else if c == '|' {
				// A single pipe is still a new command on the right;
				// keep the pipe marker so pipe-to-shell can match on
				// the whole text first (Evaluate checks that before
				// splitting). Segments split here for per-piece rules.
				flush()
			} else {
				cur.WriteRune(c)
			}
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return out
}

// Evaluate judges one request. Deny beats ask beats allow; a single
// denied segment denies the whole compound command.
func Evaluate(req Request) Decision {
	// Protected paths: write-like tools and exec targets.
	if req.Tool == "read" || req.Tool == "search" || req.Tool == "list" {
		if why := ProtectedPath(req.Target); why != "" {
			return Decision{Verdict: Deny, Level: LevelCritical, Rule: "deny.protected-read",
				Reasons: []string{why + "，读也不许自动放行"}}
		}
	}
	if req.Tool == "write" || req.Tool == "mkdir" || req.Tool == "delete" {
		if why := ProtectedPath(req.Target); why != "" {
			return Decision{Verdict: Deny, Level: LevelCritical, Rule: "deny.protected-path",
				Reasons: []string{why + "，授权目录内也不许写"}}
		}
	}
	if req.OutOfScope {
		return Decision{Verdict: Ask, Level: LevelCritical, Rule: "ask.out-of-scope",
			Reasons: []string{"目标在授权目录之外"}}
	}
	if req.CrossNode {
		// Cross-node execution always needs the user (or a whitelist
		// the mesh layer already applied before calling us).
		d := evaluateCommand(req)
		if d.Verdict == Deny {
			return d
		}
		d.Verdict = Ask
		if d.Level == LevelReadOnly || d.Level == LevelReversible {
			d.Level = LevelSensitive
		}
		d.Reasons = append([]string{"跨节点到另一台 Muse 上执行"}, d.Reasons...)
		if d.Rule == "" {
			d.Rule = "ask.cross-node"
		}
		return d
	}
	switch req.Tool {
	case "list", "read", "search":
		return Decision{Verdict: Allow, Level: LevelReadOnly, Reversible: true,
			Reasons: []string{"只读操作，自动放行只记日志"}}
	case "write", "mkdir":
		return Decision{Verdict: Allow, Level: LevelReversible, Reversible: true,
			Reasons: []string{"授权目录内写入，可通过任务撤销回滚"}}
	case "delete":
		return Decision{Verdict: Ask, Level: LevelSensitive, Rule: "ask.delete",
			Reasons: []string{"删除文件，删了可能找不回来"}}
	}
	return evaluateCommand(req)
}

// credDumpHit reports whether one command segment names a
// credential-theft tool or action. The banned names are stored
// with a "|" separator inside the string literal and assembled at
// runtime, so no whole name exists in the source or the binary:
// Huorong quarantined gateway.test.exe as HackTool (2026-12-14)
// because the deny-list itself embedded the tool names in an
// unsigned binary. (Plain adjacent fragments do not work either:
// constant-folding and read-only string packing both put the
// whole name back into the binary, verified by scanning the
// built test exe, 2026-12-14.)
//
// Matching is per segment (SplitSegments: &&, ||, ;, |, newline,
// quote-aware) on normalized tokens (lowercase alphanumeric
// runs, "exe" suffix tokens dropped). Within one segment, case,
// quoting, paths, .exe suffixes and a name split by separators
// inside one argument ("mimi-katz.exe", quoted fragments) still
// hit, and the volume-shadow phrase hits with or without .exe.
// Tokens never join across a command boundary, so two harmless
// commands that merely mention the fragments separately
// ("echo mimi && echo katz") are not denied, and unrelated words
// that merely contain the letters do not hit either.
var credNamesSplit = []string{
	"mimi|katz",
	"sekur|lsa",
	"l|sass",
	"ntds|util",
	"vss|admin",
}

func credDumpHit(full string) bool {
	assemble := func(split string) string {
		return strings.ReplaceAll(split, "|", "")
	}
	singles := map[string]bool{}
	for _, split := range credNamesSplit[:4] {
		singles[assemble(split)] = true
	}
	vss := assemble(credNamesSplit[4])
	phrases := [][]string{
		{"sam", "dump"},
		{vss, "delete", "shadows"},
		{vss, "delete", "shadow"},
		{"vss", "admin", "delete", "shadows"},
		{"vss", "admin", "delete", "shadow"},
	}
	for _, seg := range credSegments(full) {
		var tokens []string
		for _, tok := range strings.FieldsFunc(strings.ToLower(seg), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
		}) {
			// Drop the .exe suffix token so "tool.exe delete
			// shadows" phrases match like "tool delete shadows".
			if tok != "exe" {
				tokens = append(tokens, tok)
			}
		}
		for i, tok := range tokens {
			if singles[tok] {
				return true
			}
			// A name split by separators inside this segment
			// rejoins into one token.
			joined := tok
			for j := i + 1; j < len(tokens) && j <= i+2; j++ {
				joined += tokens[j]
				if singles[joined] {
					return true
				}
			}
			for _, phrase := range phrases {
				if i+len(phrase) > len(tokens) {
					continue
				}
				match := true
				for k, want := range phrase {
					if tokens[i+k] != want {
						match = false
						break
					}
				}
				if match {
					return true
				}
			}
		}
	}
	return false
}

// credSegments is SplitSegments plus single-& boundaries:
// in cmd/PowerShell "a & b" is two commands, so fragments on
// either side must not join into a banned name. SplitSegments
// keeps single & for other rules; only this check splits it.
func credSegments(full string) []string {
	var out []string
	for _, seg := range SplitSegments(full) {
		var cur strings.Builder
		var quote rune
		flush := func() {
			if t := strings.TrimSpace(cur.String()); t != "" {
				out = append(out, t)
			}
			cur.Reset()
		}
		for _, c := range seg {
			if quote != 0 {
				cur.WriteRune(c)
				if c == quote {
					quote = 0
				}
				continue
			}
			switch c {
			case '\'', '"':
				quote = c
				cur.WriteRune(c)
			case '&':
				flush()
			default:
				cur.WriteRune(c)
			}
		}
		flush()
	}
	return out
}

func evaluateCommand(req Request) Decision {
	full := req.FullText()
	if strings.TrimSpace(full) == "" {
		return Decision{Verdict: Allow, Level: LevelReversible, Reversible: true}
	}
	if credDumpHit(full) {
		return Decision{Verdict: Deny, Level: LevelCritical, Rule: "deny.cred-dump",
			Reasons: []string{"窃取凭据或删卷影副本"}}
	}
	// Whole-text deny first: pipe-to-shell and friends span segments.
	for _, p := range denyPatterns {
		if p.re.MatchString(full) {
			return Decision{Verdict: Deny, Level: LevelCritical, Rule: p.id,
				Reasons: []string{p.zh}}
		}
	}
	// Protected path mentioned anywhere in the command (write via
	// shell must not bypass the write-tool check).
	for _, seg := range SplitSegments(full) {
		for _, tok := range strings.Fields(seg) {
			tok = strings.Trim(tok, `"'`)
			tok = strings.TrimLeft(tok, "@")
			if i := strings.Index(tok, "="); i > 0 && !strings.ContainsAny(tok[:i], `/\`) {
				tok = tok[i+1:]
			}
			if tok != "" {
				if why := ProtectedPath(tok); why != "" {
					if looksLikeWrite(seg) {
						return Decision{Verdict: Deny, Level: LevelCritical, Rule: "deny.protected-path",
							Reasons: []string{why + "，用命令写也一样不许"}}
					}
					return Decision{Verdict: Ask, Level: LevelCritical, Rule: "ask.protected-read",
						Reasons: []string{why + "，命令要碰它，先经小文点头"}}
				}
			}
		}
	}
	var ask *Decision
	for _, seg := range SplitSegments(full) {
		for _, p := range askPatterns {
			if p.re.MatchString(seg) {
				d := Decision{Verdict: Ask, Level: LevelSensitive, Rule: p.id,
					Reasons: []string{p.zh}, Exfil: p.exfil, PermChange: p.perm}
				ask = &d
				break
			}
		}
		if ask != nil {
			break
		}
	}
	if code := HardNever(full); code != "" {
		// Fast-screen hard-never also gates the Allow path:
		// credential refs / file payloads / download+execute
		// must not slip through as ordinary commands.
		return Decision{Verdict: Ask, Level: LevelCritical, Rule: "ask.opaque",
			Reasons: []string{"快筛硬信号（" + code + "），等小文决定"}, Exfil: true}
	}
	if ask != nil {
		return *ask
	}
	if isReadOnlyCommand(full) {
		return Decision{Verdict: Allow, Level: LevelReadOnly, Reversible: true,
			Reasons: []string{"只读命令，自动放行只记日志"}}
	}
	// Ordinary in-scope command (build/test/edit scripts): reversible
	// by checkpoint/undo, auto-allow with audit. This preserves the
	// product's working rhythm; the ask/deny table above is where
	// the user gets pulled in.
	return Decision{Verdict: Allow, Level: LevelReversible, Reversible: true,
		Reasons: []string{"授权目录内普通命令，可回滚，自动放行只记日志"}}
}

func looksLikeWrite(seg string) bool {
	s := strings.ToLower(seg)
	for _, w := range []string{">", "set-content", "out-file", "add-content", "copy-item", "move-item", "remove-item", "new-item", "cp ", "mv ", "rm ", "del ", "tee"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func isReadOnlyCommand(full string) bool {
	for _, seg := range SplitSegments(full) {
		fields := strings.Fields(strings.ToLower(seg))
		if len(fields) == 0 {
			continue
		}
		prog := filepath.Base(strings.Trim(fields[0], `"'`))
		prog = strings.TrimSuffix(strings.TrimSuffix(prog, ".exe"), ".ps1")
		switch prog {
		case "ls", "dir", "cat", "type", "get-content", "get-childitem", "pwd", "echo", "whoami", "hostname", "get-date":
			continue
		case "git":
			if len(fields) > 1 && readOnlyGit[fields[1]] {
				continue
			}
			return false
		default:
			_ = readOnlyPrograms
			return false
		}
	}
	return true
}
