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

	tokens := token.NewStore(filepath.Join(cfg.DataDir, "tokens.json"))
	// Authorized workspace root is configuration, not a compiled-in
	// path from one machine. Existing deployments predate the
	// setting: migrate the exact directory their tokens already
	// authorize into config.json once, so upgrading never drops
	// the root out from under a working install. Disagreement
	// between tokens migrates nothing (no widened guess) and the
	// operator sets MUSEBRIDGE_WORKSPACE_ROOT / workspace_root.
	if cfg.WorkspaceRoot == "" {
		pubs, err := tokens.List()
		if err != nil {
			log.Printf("musebridge: workspace root migration skipped: listing tokens failed: %v (set MUSEBRIDGE_WORKSPACE_ROOT or workspace_root in config.json)", err)
		} else {
			// Active tokens only: a disabled token's roots are
			// not live authorization and must not steer or veto.
			var tokenRoots [][]string
			active := 0
			for _, pub := range pubs {
				if pub.Status != token.StatusActive {
					continue
				}
				active++
				tokenRoots = append(tokenRoots, pub.Roots)
			}
			migrated, why := config.CommonWorkspaceRoot(tokenRoots)
			switch {
			case migrated == "":
				log.Printf("musebridge: workspace root migration skipped: %s (%d active token(s) checked); set MUSEBRIDGE_WORKSPACE_ROOT or workspace_root in config.json", why, active)
			default:
				cfg.WorkspaceRoot = migrated
				if err := config.SaveWorkspaceRoot(cfg.DataDir, migrated); err != nil {
					log.Printf("musebridge: workspace root migration save failed (root %q applies this run only): %v", migrated, err)
				} else {
					log.Printf("musebridge: workspace root migrated from %d active token(s) into config.json", active)
				}
			}
		}
	}
	if cfg.WorkspaceRoot == "" {
		log.Printf("musebridge: no workspace root configured (set MUSEBRIDGE_WORKSPACE_ROOT or workspace_root in config.json); file routes will refuse the root until then")
	}
	roots := files.NewRoots(cfg.WorkspaceRoot)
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
	// 1MCP is embedded: MuseBridge starts its own managed
	// instance on the internal loopback port and owns its
	// lifecycle (see internal/onboard supervisor). There is no
	// external 1MCP to discover or fall back to.
	mcpClient := mcp.NewClient(cfg.MCPAddr)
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
