// Command musebridge is the MuseBridge desktop app (v0.3.0 skeleton).
//
// Startup order (design doc section 1.3): single-instance lock, WebView
// check, read config, start the Go backend on loopback, then open the
// MyGo window and register the tray. Any step failing means no empty
// window: the process logs the error and exits.
package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"

	"github.com/ASTACLE/MuseBridge/internal/activity"
	"github.com/ASTACLE/MuseBridge/internal/audit"
	"github.com/ASTACLE/MuseBridge/internal/config"
	"github.com/ASTACLE/MuseBridge/internal/exec"
	"github.com/ASTACLE/MuseBridge/internal/files"
	"github.com/ASTACLE/MuseBridge/internal/gateway"
	"github.com/ASTACLE/MuseBridge/internal/mcp"
	"github.com/ASTACLE/MuseBridge/internal/shell"
	"github.com/ASTACLE/MuseBridge/internal/token"
)

func main() {
	cfg := config.Default()

	if err := setupLogging(cfg.DataDir); err != nil {
		log.Fatalf("musebridge: open log file: %v", err)
	}
	log.Printf("musebridge %s starting", config.Version)

	if !shell.RequestSingleInstance() {
		log.Printf("musebridge: another instance is already running, exiting")
		return
	}

	if !mygo.WebViewAvailable() {
		log.Fatalf("musebridge: system WebView (WebView2 Runtime) is not available, cannot open the window")
	}

	roots := files.DefaultRoots()
	tokens := token.NewStore(filepath.Join(cfg.DataDir, "tokens.json"))
	aud, err := audit.New(cfg.DataDir)
	if err != nil {
		log.Fatalf("musebridge: open audit log: %v", err)
	}
	act := activity.NewStore(cfg.DataDir)
	jobs := exec.NewJobStore()
	// The exec runner starts the launcher directly
	// (internal/exec). Its hash is recorded at startup and
	// re-checked before every run; a missing or changed launcher
	// means execution is refused, never run bare.
	runner := exec.NewRunner(filepath.Join(exeDir(), "musebridge-launcher.exe"), aud, jobs.Notify)
	if ok, why := runner.RunnerAvailable(); !ok {
		log.Printf("musebridge: launcher unavailable: %s (execution will be refused)", why)
	} else {
		log.Printf("musebridge: launcher ok")
	}
	mcpClient := mcp.NewClient(cfg.MCPAddr)
	// 1MCP loopback first; on connect failure alternate between
	// Tailscale Serve discovery and loopback so neither a dead
	// Serve mapping nor a loopback lease refusal wedges the gateway.
	// An explicit MUSEBRIDGE_MCP_ADDR always wins and disables this.
	if os.Getenv("MUSEBRIDGE_MCP_ADDR") == "" {
		serveNext := true
		mcpClient.SetRediscover(func() string {
			if serveNext {
				serveNext = false
				if addr := config.DiscoverMCPAddr(); addr != "" {
					return addr
				}
				return config.LocalMCPAddr
			}
			serveNext = true
			return config.LocalMCPAddr
		})
	}
	srv := gateway.NewServer(cfg,
		mcpClient,
		roots,
		files.NewGuard(roots, exeDir()),
		tokens, act, jobs, aud, runner)
	go func() {
		if err := srv.Start(); err != nil {
			log.Fatalf("musebridge: backend failed: %v", err)
		}
	}()
	if err := srv.WaitReady(5 * time.Second); err != nil {
		log.Fatalf("musebridge: backend did not start listening: %v", err)
	}
	cfg.Addr = srv.Addr()
	log.Printf("musebridge: backend listening on %s", cfg.Addr)

	sh := shell.New(cfg.BackendURL())
	srv.OpenMainWindow = sh.ShowWindow

	// Closing every window must not quit the process; the tray owns quitting.
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		sh.ShowWindow()
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		sh.SetQuitting(true)
	})
	mygo.App.OnWillQuit(func(e *mygo.QuitEvent) {
		sh.Cleanup()
		srv.Shutdown()
	})
	mygo.App.WhenReady(func() {
		if err := sh.Ready(); err != nil {
			log.Fatalf("musebridge: open window: %v", err)
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatalf("musebridge: app run failed: %v", err)
	}
}

// exeDir returns the directory holding the running program, for the
// path guard's write-protected program directory.
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// setupLogging writes logs to stderr and to a file under the data dir,
// so a windowsgui build (no console) still leaves something to read.
func setupLogging(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dataDir, "musebridge.log"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return nil
}
