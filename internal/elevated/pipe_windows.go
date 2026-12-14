//go:build windows

package elevated

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Named-pipe result channel. The gateway (normal privilege)
// creates the pipe; the elevated helper connects and writes the
// bounded result. The DACL grants only the pipe owner and
// administrators — the default pipe DACL would let any local
// user read, which is exactly the forgery surface the nonce and
// ACL together close. No result ever lands in a shared temp file.

var (
	kernel32    = syscall.NewLazyDLL("kernel32.dll")
	advapi32    = syscall.NewLazyDLL("advapi32.dll")
	createPipe  = kernel32.NewProc("CreateNamedPipeW")
	connectPipe = kernel32.NewProc("ConnectNamedPipe")
	createFile  = kernel32.NewProc("CreateFileW")
	waitPipe    = kernel32.NewProc("WaitNamedPipeW")
	convertSDDL = advapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	localFree   = kernel32.NewProc("LocalFree")
	getClientPID = kernel32.NewProc("GetNamedPipeClientProcessId")
	openProcess  = kernel32.NewProc("OpenProcess")
	queryImage   = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
	pipeAccessDuplex      = 0x00000003
	pipeTypeByte          = 0x00000000
	pipeWait              = 0x00000000
	pipeRejectRemote      = 0x00000008
	pipeFirstInstance     = 0x00080000
	processQueryLimited   = 0x1000
	invalidHandle         = ^uintptr(0)
	genericReadWrite      = 0xC0000000
	openExisting          = 3
	fileFlagOverlappedOff = 0
)

type securityAttributes struct {
	Length             uint32
	SecurityDescriptor uintptr
	InheritHandle      int32
}

type pipeListener struct {
	handle    syscall.Handle
	name      string
	closeOnce sync.Once
	accepted  bool
}

type pipeConn struct {
	handle syscall.Handle
}

func pipePath(name string) string { return `\\.\pipe\` + name }

// ListenPipe creates the one-shot result pipe.
func ListenPipe(name string) (net.Listener, error) {
	if !pipeNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid pipe name")
	}
	// D:P = protected DACL; OW = owner, BA = builtin admins.
	sddl, _ := syscall.UTF16PtrFromString("D:P(A;;GA;;;OW)(A;;GA;;;BA)")
	var sd uintptr
	r, _, err := convertSDDL.Call(uintptr(unsafe.Pointer(sddl)), 1,
		uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return nil, fmt.Errorf("pipe security descriptor: %v", err)
	}
	defer localFree.Call(sd)
	sa := securityAttributes{
		Length:             uint32(unsafe.Sizeof(securityAttributes{})),
		SecurityDescriptor: sd,
	}
	path, _ := syscall.UTF16PtrFromString(pipePath(name))
	h, _, err := createPipe.Call(
		uintptr(unsafe.Pointer(path)),
		pipeAccessDuplex|pipeFirstInstance,
		pipeTypeByte|pipeWait|pipeRejectRemote,
		1, // one instance: exactly one helper may connect
		65536, 65536, 0,
		uintptr(unsafe.Pointer(&sa)),
	)
	if h == invalidHandle {
		return nil, fmt.Errorf("create pipe: %v", err)
	}
	return &pipeListener{handle: syscall.Handle(h), name: name}, nil
}

func (l *pipeListener) Accept() (net.Conn, error) {
	r, _, err := connectPipe.Call(uintptr(l.handle), 0)
	if r == 0 {
		// ERROR_PIPE_CONNECTED (535): client connected first.
		if errno, ok := err.(syscall.Errno); !ok || errno != 535 {
			return nil, fmt.Errorf("connect pipe: %v", err)
		}
	}
	l.accepted = true // handle ownership moves to the conn
	return &pipeConn{handle: l.handle}, nil
}

func (l *pipeListener) Close() error {
	var err error
	l.closeOnce.Do(func() {
		if !l.accepted {
			err = syscall.CloseHandle(l.handle)
		}
	})
	return err
}
func (l *pipeListener) Addr() net.Addr {
	return &net.UnixAddr{Name: pipePath(l.name), Net: "pipe"}
}

// DialPipe connects the helper to the gateway's result pipe,
// waiting briefly for the gateway to create it.
func DialPipe(name string) (net.Conn, error) {
	if !pipeNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid pipe name")
	}
	path, _ := syscall.UTF16PtrFromString(pipePath(name))
	deadline := time.Now().Add(30 * time.Second)
	for {
		h, _, err := createFile.Call(
			uintptr(unsafe.Pointer(path)),
			genericReadWrite, 0, 0, openExisting, fileFlagOverlappedOff, 0,
		)
		if h != invalidHandle {
			return &pipeConn{handle: syscall.Handle(h)}, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("open pipe: %v", err)
		}
		waitPipe.Call(uintptr(unsafe.Pointer(path)), 1000)
		time.Sleep(100 * time.Millisecond)
	}
}

func (c *pipeConn) Read(b []byte) (int, error) {
	var done uint32
	err := syscall.ReadFile(c.handle, b, &done, nil)
	if err != nil {
		return int(done), err
	}
	return int(done), nil
}

func (c *pipeConn) Write(b []byte) (int, error) {
	var done uint32
	err := syscall.WriteFile(c.handle, b, &done, nil)
	return int(done), err
}

func (c *pipeConn) Close() error                       { return syscall.CloseHandle(c.handle) }
func (c *pipeConn) LocalAddr() net.Addr                { return &net.UnixAddr{Name: "pipe", Net: "pipe"} }
func (c *pipeConn) RemoteAddr() net.Addr               { return &net.UnixAddr{Name: "pipe", Net: "pipe"} }
func (c *pipeConn) SetDeadline(time.Time) error        { return nil }
func (c *pipeConn) SetReadDeadline(time.Time) error    { return nil }
func (c *pipeConn) SetWriteDeadline(time.Time) error   { return nil }

// VerifyPipeClient proves the connected client is the elevated
// helper executable itself. This replaces any shared secret:
// secrets on command lines are readable by same-user processes,
// but a process image path inside the install directory is not
// forgeable without write access there.
func VerifyPipeClient(conn net.Conn, helperPath string) error {
	pc, ok := conn.(*pipeConn)
	if !ok {
		return fmt.Errorf("not a pipe connection")
	}
	var pid uint32
	r, _, err := getClientPID.Call(uintptr(pc.handle), uintptr(unsafe.Pointer(&pid)))
	if r == 0 {
		return fmt.Errorf("pipe client pid: %v", err)
	}
	h, _, err := openProcess.Call(processQueryLimited, 0, uintptr(pid))
	if h == 0 {
		return fmt.Errorf("open pipe client: %v", err)
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, err = queryImage.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return fmt.Errorf("pipe client image: %v", err)
	}
	image := syscall.UTF16ToString(buf[:size])
	if !strings.EqualFold(image, helperPath) {
		return fmt.Errorf("pipe client is not the elevated helper")
	}
	return nil
}
