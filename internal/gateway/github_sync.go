package gateway

import (
	"context"
	"errors"
	"fmt"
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

// bareRepoPath resolves the local mirror bare repo: MB_GIT_MIRROR
// wins, else <workspace root>/git-mirror/MuseBridge.git derived
// from the configured authorized root. No compiled-in path from
// one operator's disk; unconfigured root yields "" and callers
// report the mirror as not ready instead of probing a stranger's
// drive layout.
func (s *Server) bareRepoPath() string {
	if p := os.Getenv("MB_GIT_MIRROR"); p != "" {
		return p
	}
	root, ok := s.roots.Dir("muse")
	if !ok || root == "" {
		return ""
	}
	return filepath.Join(root, "git-mirror", "MuseBridge.git")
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

func (s *Server) probeGitHub() (loggedIn bool, repo string) {
	ghProbe.mu.Lock()
	defer ghProbe.mu.Unlock()
	if ghProbe.valid && time.Since(ghProbe.at) < 5*time.Minute {
		return ghProbe.loggedIn, ghProbe.repo
	}
	ghProbe.loggedIn, _ = githubCredentialExists()
	ghProbe.repo = s.githubRepoName()
	ghProbe.at, ghProbe.valid = time.Now(), true
	return ghProbe.loggedIn, ghProbe.repo
}

// githubCredentialExists checks the Windows credential manager
// for a github.com entry without reading its value.
// (exists, err): err means "could not check" and must never be
// read as "absent" — that would fake a successful disconnect.
func githubCredentialExists() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmdkey", "/list:git:https://github.com")
	procwin.Hide(cmd)
	out, err := cmd.CombinedOutput()
	s := string(out)
	if strings.Contains(s, "* NONE *") {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cmdkey 回读失败：%v（%s）", err, firstLine(s))
	}
	return strings.Contains(s, "github.com"), nil
}

var repoURLRe = regexp.MustCompile(`github\.com[:/]([^/]+/[^/.]+)`)

func (s *Server) githubRepoName() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", s.bareRepoPath(), "remote", "get-url", "github")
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
func (s *Server) lastSync() (string, string) {
	queue := filepath.Join(filepath.Dir(s.bareRepoPath()), ".mb-sync-queue")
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
	loggedIn, repo := s.probeGitHub()
	at, result := s.lastSync()
	return map[string]any{
		"logged_in": loggedIn, "phase": phase, "message": message,
		"repo": repo, "last_sync_at": at, "last_sync_result": result,
		"mirror_ready": dirExists(s.bareRepoPath()),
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
	cmd := exec.CommandContext(pushCtx, "git", "-C", s.bareRepoPath(),
		"push", "--force", "github", "main:main", "refs/tags/*:refs/tags/*")
	procwin.Hide(cmd)
	// Silent: auto-push must never pop a credential window.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	out, err := cmd.CombinedOutput()
	if err != nil {
		ghSync.set("error", "推送失败："+firstLine(string(out))+"。登录状态还在，点「立即同步」重试")
		return
	}
	// Read-back verify like pc-mirror.ps1: push exit 0 alone is
	// not proof GitHub main matches the bare repo.
	if verr := s.verifyMirrorReadBack(pushCtx); verr != nil {
		ghSync.set("error", "推送后回读不一致，没报已同步："+verr.Error()+"。点「立即同步」重试")
		return
	}
	// Record success in the mirror log + clear queue, fill repo URL.
	// The push itself succeeded; local bookkeeping failures must
	// still be visible instead of a clean "done" (a leftover
	// pending marker re-pushes later, a missing log line hides
	// the sync from the mirror history).
	var warnings []string
	queue := filepath.Join(filepath.Dir(s.bareRepoPath()), ".mb-sync-queue")
	if err := os.MkdirAll(queue, 0o755); err != nil {
		warnings = append(warnings, "同步队列目录建不了："+err.Error())
	} else {
		f, ferr := os.OpenFile(filepath.Join(queue, "mirror.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if ferr != nil {
			warnings = append(warnings, "同步记录写不了："+ferr.Error())
		} else {
			if _, werr := f.WriteString(time.Now().Format("2006-01-02T15:04:05") + " mirrored to github ok (via MB GitHub 同步插件)\n"); werr != nil {
				warnings = append(warnings, "同步记录写失败："+werr.Error())
			}
			if cerr := f.Close(); cerr != nil {
				warnings = append(warnings, "同步记录关闭失败："+cerr.Error())
			}
		}
		pendings, _ := filepath.Glob(filepath.Join(queue, "*.pending"))
		for _, pf := range pendings {
			if rerr := os.Remove(pf); rerr != nil && !os.IsNotExist(rerr) {
				warnings = append(warnings, "待同步标记没清掉，之后会自动再推一次确认："+rerr.Error())
			}
		}
	}
	invalidateGHProbe()
	if _, repo := s.probeGitHub(); repo != "" {
		s.act.SetRepoURL("https://github.com/" + repo)
	}
	if len(warnings) > 0 {
		ghSync.set("done", "已同步到 GitHub，但本地记录有问题："+strings.Join(warnings, "；"))
		return
	}
	ghSync.set("done", "已同步到 GitHub，之后每次改动自动镜像")
}

func (s *Server) localGitHubSyncNowHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if loggedIn, _ := s.probeGitHub(); !loggedIn {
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
	// Remove stored github.com git credentials (values never read),
	// then read back: cmdkey also errors when the entry is already
	// gone, so the delete exit code alone proves nothing either
	// way. Only "credential no longer present" is success; a
	// credential that survives must be reported, not hidden
	// behind an "已删除" message.
	err := deleteGitHubCredential(func() error {
		cmd := exec.CommandContext(ctx, "cmdkey", "/delete:git:https://github.com")
		procwin.Hide(cmd)
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			return fmt.Errorf("%v（%s）", runErr, firstLine(string(out)))
		}
		return nil
	}, githubCredentialExists)
	invalidateGHProbe()
	if err != nil {
		msg := "断开失败：" + err.Error() + "。GitHub 登录凭据可能还在这台电脑上，可在 Windows 凭据管理器里手动删 git:https://github.com"
		ghSync.set("error", msg)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": msg})
		return
	}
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

// deleteGitHubCredential runs the credential delete, then verifies
// by read-back. Success means the credential is absent afterwards
// (deleted now or never existed — cmdkey errors on a missing
// entry, which must not fail an already-disconnected state).
// Failure means it is still present, whatever the delete said.
func deleteGitHubCredential(deleteFn func() error, existsFn func() (bool, error)) error {
	delErr := deleteFn()
	exists, checkErr := existsFn()
	if checkErr != nil {
		return fmt.Errorf("删后回读查不了，不能确认已删除：%w", checkErr)
	}
	if !exists {
		return nil
	}
	if delErr != nil {
		return fmt.Errorf("删除命令失败：%w，且回读确认凭据还在", delErr)
	}
	return errors.New("删除命令没报错，但回读确认凭据还在")
}

// verifyMirrorReadBack compares GitHub main (ls-remote) with the
// bare repo main. Extra remote tags are reported with guidance
// instead of an unexplained permanent mismatch.
func (s *Server) verifyMirrorReadBack(ctx context.Context) error {
	local := exec.CommandContext(ctx, "git", "-C", s.bareRepoPath(), "rev-parse", "refs/heads/main")
	procwin.Hide(local)
	localOut, err := local.Output()
	if err != nil {
		return fmt.Errorf("读本地裸仓 main 失败：%v", err)
	}
	remote := exec.CommandContext(ctx, "git", "-C", s.bareRepoPath(), "ls-remote", "github", "refs/heads/main")
	procwin.Hide(remote)
	remote.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	remoteOut, err := remote.Output()
	if err != nil {
		return fmt.Errorf("回读 GitHub main 失败：%v", err)
	}
	localSHA := strings.TrimSpace(string(localOut))
	remoteSHA := strings.Fields(string(remoteOut))
	if len(remoteSHA) == 0 || remoteSHA[0] != localSHA {
		return fmt.Errorf("GitHub main 与本地不一致（本地 %s）", localSHA)
	}
	return nil
}
