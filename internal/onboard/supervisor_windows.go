//go:build windows

package onboard

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ASTACLE/MuseBridge/internal/config"
)

// The embedded 1MCP supervisor. MuseBridge starts 1MCP as its
// own child process on an internal loopback port, binds it to a
// Job Object with KILL_ON_JOB_CLOSE (force-killing MuseBridge
// kills the whole 1MCP tree, tools included), restarts it with
// backoff if it crashes, and stops it on graceful quit. This is
// the only 1MCP MuseBridge uses; an external instance on 3050
// or from a scheduled task is never adopted.

type mcpSupervisor struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	job       uintptr
	loop      bool
	stop      bool
	done      chan struct{}
	dataDir   string
	workspace string
}

var sup mcpSupervisor

func supLoop(done chan struct{}) {
	defer close(done)
	backoff := 2 * time.Second
	for {
		sup.mu.Lock()
		stop, dataDir, workspace := sup.stop, sup.dataDir, sup.workspace
		sup.mu.Unlock()
		if stop {
			break
		}
		if err := InstallOrUpdate(dataDir, workspace, false); err != nil {
			log.Printf("musebridge: embedded 1MCP install: %v", err)
			if !supSleep(30 * time.Second) {
				break
			}
			continue
		}
		started := time.Now()
		err := runEmbeddedOnce(dataDir, workspace)
		sup.mu.Lock()
		stopped := sup.stop
		sup.mu.Unlock()
		if stopped {
			break
		}
		if err != nil {
			log.Printf("musebridge: embedded 1MCP exited: %v (restart in %s)", err, backoff)
			setEmbeddedState(dataDir, false, 0, "error", "内部 1MCP 退出，正在自动重启")
		}
		if time.Since(started) > time.Minute {
			backoff = 2 * time.Second
		}
		if !supSleep(backoff) {
			break
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
	sup.mu.Lock()
	sup.loop = false
	sup.cmd = nil
	dataDir := sup.dataDir
	sup.mu.Unlock()
	if dataDir != "" {
		setEmbeddedState(dataDir, false, 0, "", "")
	}
}

func supSleep(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		sup.mu.Lock()
		stop := sup.stop
		sup.mu.Unlock()
		if stop {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
	return true
}

func runEmbeddedOnce(dataDir, workspace string) error {
	installer := InstallerDir()
	runtime := RuntimeDir(dataDir)
	if installer == "" {
		return fmt.Errorf("没找到自带安装器文件夹")
	}
	if !RuntimeReady(runtime) {
		return fmt.Errorf("托管运行时不完整")
	}
	if mcpReachable() {
		// Something else already holds the internal port. Do not
		// adopt it and do not kill an unknown process.
		return fmt.Errorf("内部端口 %d 被其他程序占用", config.ManagedMCPPort)
	}
	if err := writeMCPConfig(dataDir, workspace); err != nil {
		return err
	}
	node := filepath.Join(installer, "node.exe")
	if err := verifyNode(node); err != nil {
		return err
	}
	cli := PackageEntry(runtime, "@1mcp/agent")
	cfgPath := EmbeddedConfigPath(dataDir)
	cmd := exec.Command(node, cli, "serve",
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(config.ManagedMCPPort),
		"--config", cfgPath,
		"--config-dir", EmbeddedConfigDir(dataDir),
		"--enable-config-reload",
	)
	cmd.Dir = runtime
	cmd.Env = append(os.Environ(),
		"PATH="+installer+";"+filepath.Join(runtime, "node_modules", ".bin")+";"+os.Getenv("PATH"),
		"NO_PROXY=127.0.0.1,localhost",
	)
	cmd.Env = append(cmd.Env, proxyEnv()...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	logFile := openMCPLog(dataDir)
	if logFile != nil {
		defer logFile.Close()
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}
	job, err := createKillJob()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		closeJob(job)
		return err
	}
	if err := assignToJob(job, cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		closeJob(job)
		return err
	}
	sup.mu.Lock()
	sup.cmd, sup.job = cmd, job
	sup.mu.Unlock()
	setEmbeddedState(dataDir, true, cmd.Process.Pid, "ready", "1MCP 已在 MuseBridge 内部运行")
	log.Printf("musebridge: embedded 1MCP started pid=%d port=%d", cmd.Process.Pid, config.ManagedMCPPort)
	err = cmd.Wait()
	sup.mu.Lock()
	if sup.cmd == cmd {
		sup.cmd, sup.job = nil, 0
	}
	sup.mu.Unlock()
	closeJob(job)
	return err
}

func openMCPLog(dataDir string) *os.File {
	path := filepath.Join(dataDir, "1mcp.log")
	if info, err := os.Stat(path); err == nil && info.Size() > 10<<20 {
		_ = os.Rename(path, path+".old")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil
	}
	return f
}

func setEmbeddedState(dataDir string, embedded bool, pid int, status, message string) {
	st := LoadInstallerState(dataDir)
	st.Managed = true
	st.Embedded = embedded
	st.PID = pid
	if status != "" {
		st.Status = status
	}
	if message != "" {
		st.Message = message
	}
	if embedded && st.Versions == nil {
		st.Versions = InstalledVersions(RuntimeDir(dataDir))
	}
	_ = SaveInstallerState(dataDir, st)
}

// StopManagedMCP stops the embedded instance (app quit). The Job
// Object termination takes the whole tool tree with it.
func StopManagedMCP() {
	sup.mu.Lock()
	sup.stop = true
	cmd, job, done := sup.cmd, sup.job, sup.done
	sup.mu.Unlock()
	if job != 0 {
		terminateJob(job)
	} else if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	}
}

func restartManagedMCP(dataDir, workspace string) {
	StopManagedMCP()
	EnsureMCPAt(dataDir, workspace)
}

// --- Job Object (KILL_ON_JOB_CLOSE) ---

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x00002000
	// AssignProcessToJobObject needs only PROCESS_SET_QUOTA |
	// PROCESS_TERMINATE. Requesting PROCESS_ALL_ACCESS here was
	// needless privilege and one of the signals that made Huorong
	// score the test binary as a hack tool (2026-12-14).
	processJobAssignAccess = 0x00000100 | 0x00000001
)

type jobBasicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}
type jobExtendedLimit struct {
	BasicLimit             jobBasicLimit
	IoInfo                 [6]uint64
	ProcessMemoryLimit     uintptr
	JobMemoryLimit         uintptr
	PeakProcessMemoryLimit uintptr
	PeakJobMemoryLimit     uintptr
}

func createKillJob() (uintptr, error) {
	job, _, err := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return 0, fmt.Errorf("CreateJobObject: %w", err)
	}
	limits := jobExtendedLimit{}
	limits.BasicLimit.LimitFlags = jobObjectLimitKillOnJobClose
	r1, _, callErr := procSetInformationJobObject.Call(job,
		uintptr(jobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&limits)),
		uintptr(unsafe.Sizeof(limits)))
	if r1 == 0 {
		closeJob(job)
		return 0, fmt.Errorf("SetInformationJobObject: %w", callErr)
	}
	return job, nil
}

func assignToJob(job uintptr, pid int) error {
	h, _, err := procOpenProcess.Call(processJobAssignAccess, 0, uintptr(pid))
	if h == 0 {
		return fmt.Errorf("OpenProcess: %w", err)
	}
	defer procCloseHandle.Call(h)
	r1, _, callErr := procAssignProcessToJobObject.Call(job, h)
	if r1 == 0 {
		return fmt.Errorf("AssignProcessToJobObject: %w", callErr)
	}
	return nil
}

func terminateJob(job uintptr) {
	if job != 0 {
		procTerminateJobObject.Call(job, 1)
	}
}
func closeJob(job uintptr) {
	if job != 0 {
		procCloseHandle.Call(job)
	}
}
