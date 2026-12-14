//go:build windows

package exec

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// run_windows.go is the launcher side of the process runner,
// Windows only. It talks to kernel32 directly through the standard
// library's LazyDLL (no extra dependency), because the calls it
// needs — a Job Object, CreateProcess — are not in the standard
// syscall package.
//
// Sandbox (re-enabled 2026-12-14, reversing the 2026-12-08 cut):
// when enabled the child runs under a restricted token
// (DISABLE_MAX_PRIVILEGE) inside a Job Object with KILL_ON_JOB_CLOSE,
// memory/process caps and UI limits. Write confinement and egress
// allowlisting are NOT system-enforced (see sandbox.go) and the
// per-job status file says so plainly. If the restricted token
// cannot be created/used, the job still runs job-only and the
// status file records the degradation — never a fake "sandboxed".
//
// Order of operations: validate, create the Job Object, create
// stdout/stderr pipes, start the child suspended, assign it to the
// job, resume it, wait for it to exit, kill the rest of the job
// (a child that outlives its parent must not escape), drain the
// pipes, and exit with the child's exit code.
//
// The Job Object handle is created non-inheritable and is never
// handed to the child: killing the launcher closes the only handle
// to the job, which is what makes KILL_ON_JOB_CLOSE fire. The
// pipes' write ends ARE inheritable (that is how the child gets
// them); the parent closes its own copies right after starting the
// child so EOF arrives when the job dies.

const (
	createSuspended          = 0x00000004
	createUnicodeEnvironment = 0x00000400
	createNoWindow           = 0x08000000
	createNewConsole         = 0x00000010
	startfUseShowWindow      = 0x00000001
	swHide                   = 0

	startfUseStdHandles = 0x00000100
	handleFlagInherit   = 0x00000001

	infinite = 0xFFFFFFFF

	jobObjectExtendedLimitInformation = 9
	jobObjectBasicUIRestrictions      = 4
	uiLimitHandles                    = 0x00000001
	uiLimitReadClipboard              = 0x00000002
	uiLimitWriteClipboard             = 0x00000004
	uiLimitSystemParameters           = 0x00000008
	uiLimitDisplaySettings            = 0x00000010
	uiLimitGlobalAtoms                = 0x00000020
	uiLimitDesktop                    = 0x00000040
	uiLimitExitWindows                = 0x00000080
	disableMaxPrivilege               = 0x00000001
	tokenAssignPrimary                = 0x0001
	tokenDuplicate                    = 0x0002
	tokenQuery                        = 0x0008
	securityImpersonation             = 2
	tokenPrimary                      = 1

	jobObjectLimitKillOnJobClose = 0x00002000
	jobObjectLimitProcessMemory  = 0x00000100
	jobObjectLimitJobMemory      = 0x00000200
	jobObjectLimitActiveProcess  = 0x00000008
	jobMemoryLimitBytes          = 2 << 30 // 2 GiB per job
	jobProcessMemoryLimitBytes   = 2 << 30 // 2 GiB per process
	jobActiveProcessLimit        = 128
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	procCreateProcessW           = kernel32.NewProc("CreateProcessW")
	procResumeThread             = kernel32.NewProc("ResumeThread")
	procWaitForSingleObject      = kernel32.NewProc("WaitForSingleObject")
	procGetExitCodeProcess       = kernel32.NewProc("GetExitCodeProcess")
	procCreatePipe               = kernel32.NewProc("CreatePipe")
	procSetHandleInformation     = kernel32.NewProc("SetHandleInformation")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	advapi32                     = syscall.NewLazyDLL("advapi32.dll")
	procOpenProcessToken         = advapi32.NewProc("OpenProcessToken")
	procCreateRestrictedToken    = advapi32.NewProc("CreateRestrictedToken")
	procDuplicateTokenEx         = advapi32.NewProc("DuplicateTokenEx")
	procCreateProcessAsUserW     = advapi32.NewProc("CreateProcessAsUserW")
	procGetCurrentProcess        = kernel32.NewProc("GetCurrentProcess")
)

type securityAttributes struct {
	Length        uint32
	Descriptor    uintptr
	InheritHandle int32
}

// startupInfo mirrors Win32 STARTUPINFOW. Field order and types
// must match the C struct exactly.
type startupInfo struct {
	CB            uint32
	Reserved      *uint16
	Desktop       *uint16
	Title         *uint16
	X             uint32
	Y             uint32
	XSize         uint32
	YSize         uint32
	XCountChars   uint32
	YCountChars   uint32
	FillAttribute uint32
	Flags         uint32
	ShowWindow    uint16
	Reserved2     uint16
	Reserved2Ptr  *byte
	StdInput      syscall.Handle
	StdOutput     syscall.Handle
	StdError      syscall.Handle
}

type processInformation struct {
	Process   syscall.Handle
	Thread    syscall.Handle
	ProcessID uint32
	ThreadID  uint32
}

type jobobjectBasicLimitInformation struct {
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

type jobobjectExtendedLimitInformation struct {
	BasicLimit             jobobjectBasicLimitInformation
	IoInfo                 [6]uint64
	ProcessMemoryLimit     uintptr
	JobMemoryLimit         uintptr
	PeakProcessMemoryLimit uintptr
	PeakJobMemoryLimit     uintptr
}

// callErr turns a failed Proc.Call into an error. The errno comes
// from the call's own third return value: reading the thread's last
// error later (syscall.GetLastError) is unreliable, because any Go
// code in between may have reset it.
func callErr(op string, r1 uintptr, err error) error {
	if r1 == 0 {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}

func closeHandle(h syscall.Handle) {
	if h != 0 {
		procCloseHandle.Call(uintptr(h))
	}
}

// Run starts program with args and forwards the child's
// stdout/stderr to the given writers, byte for byte. It returns
// the child's exit code. A failure to start the child (bad
// arguments, no job object, CreateProcess failing) is an error;
// the caller turns it into exit 125 plus the marker line.
// Run is the sandbox-off entry (kept for callers/tests).
func Run(root, cwd string, program string, args []string, stdout, stderr io.Writer) (int, error) {
	return RunSandboxed(root, cwd, program, args, stdout, stderr, SandboxOptions{})
}

// restrictedPrimaryToken builds a primary token with all privileges
// disabled, derived from our own token.
func restrictedPrimaryToken() (syscall.Handle, error) {
	proc, _, _ := procGetCurrentProcess.Call()
	var tok syscall.Handle
	r1, _, e := procOpenProcessToken.Call(proc, uintptr(tokenAssignPrimary|tokenDuplicate|tokenQuery), uintptr(unsafe.Pointer(&tok)))
	if err := callErr("OpenProcessToken", r1, e); err != nil {
		return 0, err
	}
	defer closeHandle(tok)
	var restricted syscall.Handle
	r1, _, e = procCreateRestrictedToken.Call(uintptr(tok), uintptr(disableMaxPrivilege), 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&restricted)))
	if err := callErr("CreateRestrictedToken", r1, e); err != nil {
		return 0, err
	}
	defer closeHandle(restricted)
	var primary syscall.Handle
	r1, _, e = procDuplicateTokenEx.Call(uintptr(restricted), uintptr(tokenAssignPrimary|tokenDuplicate|tokenQuery), 0, uintptr(securityImpersonation), uintptr(tokenPrimary), uintptr(unsafe.Pointer(&primary)))
	if err := callErr("DuplicateTokenEx", r1, e); err != nil {
		return 0, err
	}
	return primary, nil
}

func RunSandboxed(root, cwd string, program string, args []string, stdout, stderr io.Writer, opts SandboxOptions) (int, error) {
	if err := ValidateInvocation(root, cwd, program, args); err != nil {
		return 0, err
	}

	// The Job Object: kill the whole tree when the last handle
	// closes, cap memory and process count. The handle is
	// non-inheritable on purpose (see the file header).
	job, _, jobErr := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return 0, fmt.Errorf("CreateJobObject: %w", jobErr)
	}
	defer closeHandle(syscall.Handle(job))
	limits := jobobjectExtendedLimitInformation{}
	limits.BasicLimit.LimitFlags = jobObjectLimitKillOnJobClose |
		jobObjectLimitProcessMemory | jobObjectLimitJobMemory |
		jobObjectLimitActiveProcess
	limits.BasicLimit.ActiveProcessLimit = jobActiveProcessLimit
	limits.ProcessMemoryLimit = jobProcessMemoryLimitBytes
	limits.JobMemoryLimit = jobMemoryLimitBytes
	r1, _, callErrno := procSetInformationJobObject.Call(job,
		uintptr(jobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&limits)),
		uintptr(unsafe.Sizeof(limits)))
	if err := callErr("SetInformationJobObject", r1, callErrno); err != nil {
		return 0, err
	}
	if opts.Enabled {
		ui := uint32(uiLimitHandles | uiLimitReadClipboard | uiLimitWriteClipboard |
			uiLimitSystemParameters | uiLimitDisplaySettings | uiLimitGlobalAtoms |
			uiLimitDesktop | uiLimitExitWindows)
		procSetInformationJobObject.Call(job, uintptr(jobObjectBasicUIRestrictions),
			uintptr(unsafe.Pointer(&ui)), uintptr(unsafe.Sizeof(ui)))
	}

	// Pipes for the child's stdout/stderr. The write ends are
	// inheritable so the child gets them; the read ends are made
	// non-inheritable so grandchildren cannot keep them open.
	pipeSA := &securityAttributes{Length: uint32(unsafe.Sizeof(securityAttributes{})), InheritHandle: 1}
	var outRead, outWrite, errRead, errWrite syscall.Handle
	r1, _, callErrno = procCreatePipe.Call(
		uintptr(unsafe.Pointer(&outRead)), uintptr(unsafe.Pointer(&outWrite)),
		uintptr(unsafe.Pointer(pipeSA)), 0)
	if err := callErr("CreatePipe stdout", r1, callErrno); err != nil {
		return 0, err
	}
	r1, _, callErrno = procCreatePipe.Call(
		uintptr(unsafe.Pointer(&errRead)), uintptr(unsafe.Pointer(&errWrite)),
		uintptr(unsafe.Pointer(pipeSA)), 0)
	if err := callErr("CreatePipe stderr", r1, callErrno); err != nil {
		closeHandle(outRead)
		closeHandle(outWrite)
		return 0, err
	}
	defer closeHandle(outRead)
	defer closeHandle(errRead)
	procSetHandleInformation.Call(uintptr(outRead), uintptr(handleFlagInherit), 0)
	procSetHandleInformation.Call(uintptr(errRead), uintptr(handleFlagInherit), 0)

	// One command line, quoted the way the C runtime expects.
	cmdLine, err := syscall.UTF16PtrFromString(quoteCommandLine(program, args))
	if err != nil {
		closeHandle(outWrite)
		closeHandle(errWrite)
		return 0, fmt.Errorf("command line: %w", err)
	}
	cwd16, err := syscall.UTF16PtrFromString(cwd)
	if err != nil {
		closeHandle(outWrite)
		closeHandle(errWrite)
		return 0, fmt.Errorf("working directory: %w", err)
	}
	si := startupInfo{CB: uint32(unsafe.Sizeof(startupInfo{}))}
	si.Flags = startfUseStdHandles | startfUseShowWindow
	si.ShowWindow = swHide
	si.StdOutput = outWrite
	si.StdError = errWrite
	var pi processInformation
	// CREATE_NO_WINDOW, never CREATE_NEW_CONSOLE: on Windows 11 a
	// new console is delegated to Windows Terminal, which ignores
	// SW_HIDE and pops a visible black window (2026-12-10). With
	// no console at all plus redirected std handles, the child and
	// its console grandchildren stay invisible.
	flags := uint32(createSuspended | createUnicodeEnvironment | createNoWindow)
	status := SandboxStatus{Enabled: opts.Enabled, Level: "off"}
	if opts.Enabled {
		status.Level = "job-only"
		status.Enforced = []string{"作业对象：杀进程树、内存/进程数上限、UI 隔离"}
		status.NotEnforced = sandboxNotEnforced()
	}
	var restrictedTok syscall.Handle
	if opts.Enabled {
		if tok, terr := restrictedPrimaryToken(); terr == nil {
			restrictedTok = tok
			defer closeHandle(restrictedTok)
		} else {
			status.Degraded = "受限令牌创建失败，降级为仅作业对象：" + terr.Error()
		}
	}
	if restrictedTok != 0 {
		r1, _, callErrno = procCreateProcessAsUserW.Call(uintptr(restrictedTok), 0,
			uintptr(unsafe.Pointer(cmdLine)),
			0, 0, 1, uintptr(flags), 0,
			uintptr(unsafe.Pointer(cwd16)),
			uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
		if r1 != 0 {
			status.Level = "restricted-token"
			status.Enforced = append([]string{"受限令牌：全部特权已禁用"}, status.Enforced...)
		} else {
			// Degrade honestly: retry as the plain user, record why.
			status.Degraded = fmt.Sprintf("受限令牌启动被拒（%v），降级为仅作业对象", callErrno)
			r1, _, callErrno = procCreateProcessW.Call(0,
				uintptr(unsafe.Pointer(cmdLine)),
				0, 0, 1, uintptr(flags), 0,
				uintptr(unsafe.Pointer(cwd16)),
				uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
		}
	} else {
		r1, _, callErrno = procCreateProcessW.Call(0,
			uintptr(unsafe.Pointer(cmdLine)),
			0, 0, 1, uintptr(flags), 0,
			uintptr(unsafe.Pointer(cwd16)),
			uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	}
	writeSandboxStatus(opts.StatusFile, status)
	// The parent's copies of the write ends close now: EOF on the
	// read ends arrives when the job's processes are gone.
	closeHandle(outWrite)
	closeHandle(errWrite)
	if err := callErr("CreateProcess", r1, callErrno); err != nil {
		return 0, err
	}
	defer closeHandle(pi.Process)
	defer closeHandle(pi.Thread)

	// Assign to the job before resuming, so no grandchild can be
	// spawned outside the job in between.
	r1, _, callErrno = procAssignProcessToJobObject.Call(job, uintptr(pi.Process))
	if err := callErr("AssignProcessToJobObject", r1, callErrno); err != nil {
		return 0, err
	}
	procResumeThread.Call(uintptr(pi.Thread))

	// Drain both pipes while the child runs.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(stdout, os.NewFile(uintptr(outRead), "child-stdout"))
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(stderr, os.NewFile(uintptr(errRead), "child-stderr"))
	}()

	// Wait for the child, then kill whatever it left behind in the
	// job (a daemonized grandchild must not escape), then drain.
	procWaitForSingleObject.Call(uintptr(pi.Process), uintptr(infinite))
	var exitCode uint32
	r1, _, callErrno = procGetExitCodeProcess.Call(uintptr(pi.Process), uintptr(unsafe.Pointer(&exitCode)))
	if err := callErr("GetExitCodeProcess", r1, callErrno); err != nil {
		return 0, err
	}
	procTerminateJobObject.Call(job, 1)
	wg.Wait()
	return int(exitCode), nil
}

// quoteCommandLine builds one Windows command line from argv, with
// the standard C-runtime quoting: an argument with no spaces,
// tabs or quotes passes through untouched, anything else is wrapped
// in double quotes with backslashes and quotes escaped.
func quoteCommandLine(program string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteArg(program))
	for _, a := range args {
		parts = append(parts, quoteArg(a))
	}
	return strings.Join(parts, " ")
}

func quoteArg(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	backslash := 0
	for _, r := range s {
		switch r {
		case '\\':
			backslash++
			b.WriteByte('\\')
		case '"':
			for i := 0; i < backslash; i++ {
				b.WriteByte('\\')
			}
			backslash = 0
			b.WriteString(`\"`)
		default:
			backslash = 0
			b.WriteRune(r)
		}
	}
	for i := 0; i < backslash; i++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}
