package gateway

import (
	"context"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// GitHub 同步插件（工具页发现卡）：点安装走 Git Credential
// Manager 网页登录，凭据只进 Windows 凭据管理器，MB 不读不存
// 凭据值。登录成功后自动镜像推送裸仓库到 GitHub。

const defaultBareRepo = `D:\Workspace\Muse\git-mirror\MuseBridge.git`

func bareRepoPath() string {
	if p := os.Getenv("MB_GIT_MIRROR"); p != "" {
		return p
	}
	return defaultBareRepo
}

type ghSyncState struct {
	mu        sync.Mutex
	phase     string // idle/waiting/done/error
	message   string
	startedAt time.Time
}

var ghSync ghSyncState

func (g *ghSyncState) set(phase, message string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.phase, g.message = phase, message
	if phase == "waiting" {
		g.startedAt = time.Now()
	}
}

// tryStart atomically claims the waiting phase so repeated install
// clicks never spawn a second login process.
func (g *ghSyncState) tryStart(message string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.phase == "waiting" {
		return false
	}
	g.phase, g.message, g.startedAt = "waiting", message, time.Now()
	return true
}

func (g *ghSyncState) get() (string, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.phase == "" {
		return "idle", ""
	}
	return g.phase, g.message
}

// Status probing spawns cmdkey/git; the tools page polls every few
// seconds, so results are cached and probing is single-flight.
// Without this (and hideWindow) every poll flashed console windows.
var ghProbe struct {
	mu       sync.Mutex
	at       time.Time
	loggedIn bool
	repo     string
	valid    bool
}

func invalidateGHProbe() {
	ghProbe.mu.Lock()
	ghProbe.valid = false
	ghProbe.mu.Unlock()
}

func probeGitHub() (loggedIn bool, repo string) {
	ghProbe.mu.Lock()
	defer ghProbe.mu.Unlock()
	if ghProbe.valid && time.Since(ghProbe.at) < 5*time.Minute {
		return ghProbe.loggedIn, ghProbe.repo
	}
	ghProbe.loggedIn = githubCredentialExists()
	ghProbe.repo = githubRepoName()
	ghProbe.at, ghProbe.valid = time.Now(), true
	return ghProbe.loggedIn, ghProbe.repo
}

// githubCredentialExists checks the Windows credential manager
// for a github.com entry without reading its value.
func githubCredentialExists() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmdkey", "/list:git:https://github.com")
	procwin.Hide(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	s := string(out)
	return strings.Contains(s, "github.com") && !strings.Contains(s, "*")
}

var repoURLRe = regexp.MustCompile(`github\.com[:/]([^/]+/[^/.]+)`)

func githubRepoName() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", bareRepoPath(), "remote", "get-url", "github")
	procwin.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	if m := repoURLRe.FindStringSubmatch(strings.TrimSpace(string(out))); m != nil {
		return m[1]
	}
	return ""
}

// lastSync reads the mirror queue log tail for a human status.
func lastSync() (string, string) {
	queue := filepath.Join(filepath.Dir(bareRepoPath()), ".mb-sync-queue")
	data, err := os.ReadFile(filepath.Join(queue, "mirror.log"))
	if err != nil {
		return "", ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "mirrored to github ok") {
			return strings.Fields(lines[i])[0], "成功"
		}
		if strings.Contains(lines[i], "github push failed") {
			return strings.Fields(lines[i])[0], "失败，已排队重试"
		}
		if strings.Contains(lines[i], "BLOCKED") {
			return strings.Fields(lines[i])[0], "被脱敏扫描拦下"
		}
	}
	return "", ""
}

func (s *Server) githubSyncStatus() map[string]any {
	phase, message := ghSync.get()
	loggedIn, repo := probeGitHub()
	at, result := lastSync()
	return map[string]any{
		"logged_in": loggedIn, "phase": phase, "message": message,
		"repo": repo, "last_sync_at": at, "last_sync_result": result,
		"mirror_ready": dirExists(bareRepoPath()),
	}
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (s *Server) localGitHubSyncHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.githubSyncStatus())
}

// install: trigger GCM browser login in the interactive session,
// then mirror-push. Runs async; the page polls status.
func (s *Server) localGitHubSyncInstallHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !ghSync.tryStart("浏览器会打开 GitHub 登录页，点登录授权即可") {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "登录窗口已经打开了，在浏览器里点登录授权"})
		return
	}
	go s.runGitHubLogin()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "浏览器会打开 GitHub 登录页，点登录授权即可"})
}

func (s *Server) runGitHubLogin() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "credential-manager", "github", "login")
	procwin.Hide(cmd) // GCM opens the browser itself; no console flash
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		ghSync.set("error", "登录没完成："+firstLine(string(out))+"。可以再点一次安装重试")
		return
	}
	ghSync.set("waiting", "登录成功，正在把代码推到 GitHub…")
	s.mirrorPush(ctx)
}

func (s *Server) mirrorPush(ctx context.Context) {
	pushCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(pushCtx, "git", "-C", bareRepoPath(),
		"push", "--force", "github", "main:main", "refs/tags/*:refs/tags/*")
	procwin.Hide(cmd)
	// Silent: auto-push must never pop a credential window.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	out, err := cmd.CombinedOutput()
	if err != nil {
		ghSync.set("error", "推送失败："+firstLine(string(out))+"。登录状态还在，点「立即同步」重试")
		return
	}
	// Record success in the mirror log + clear queue, fill repo URL.
	queue := filepath.Join(filepath.Dir(bareRepoPath()), ".mb-sync-queue")
	_ = os.MkdirAll(queue, 0o755)
	f, ferr := os.OpenFile(filepath.Join(queue, "mirror.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if ferr == nil {
		_, _ = f.WriteString(time.Now().Format("2006-01-02T15:04:05") + " mirrored to github ok (via MB GitHub 同步插件)\n")
		_ = f.Close()
	}
	_ = os.Remove(filepath.Join(queue, "pending.txt"))
	invalidateGHProbe()
	if _, repo := probeGitHub(); repo != "" {
		s.act.SetRepoURL("https://github.com/" + repo)
	}
	ghSync.set("done", "已同步到 GitHub，之后每次改动自动镜像")
}

func (s *Server) localGitHubSyncNowHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if loggedIn, _ := probeGitHub(); !loggedIn {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "还没登录 GitHub，先点安装登录"})
		return
	}
	if !ghSync.tryStart("正在同步到 GitHub…") {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "正在同步…"})
		return
	}
	go s.mirrorPush(context.Background())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "正在同步…"})
}

func (s *Server) localGitHubSyncDisconnectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Remove stored github.com git credentials (values never read).
	cmd := exec.CommandContext(ctx, "cmdkey", "/delete:git:https://github.com")
	procwin.Hide(cmd)
	_ = cmd.Run()
	invalidateGHProbe()
	ghSync.set("idle", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "已断开，GitHub 登录凭据已从这台电脑删除"})
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[:i]
	}
	if len([]rune(s)) > 160 {
		s = string([]rune(s)[:160]) + "…"
	}
	if s == "" {
		return "没有返回具体原因"
	}
	return s
}
