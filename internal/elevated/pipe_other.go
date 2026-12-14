//go:build !windows

package elevated

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
)

// Non-Windows fallback (VM tests/dev): a unix socket in the temp
// dir with the same unguessable name. Production runs on Windows
// named pipes with an owner+admins DACL (pipe_windows.go).

func pipeSockPath(name string) string {
	return filepath.Join(os.TempDir(), name+".sock")
}

func ListenPipe(name string) (net.Listener, error) {
	if !pipeNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid pipe name")
	}
	_ = os.Remove(pipeSockPath(name))
	return net.Listen("unix", pipeSockPath(name))
}

func DialPipe(name string) (net.Conn, error) {
	if !pipeNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid pipe name")
	}
	return net.Dial("unix", pipeSockPath(name))
}

// VerifyPipeClient is a no-op off Windows (dev/tests only);
// production identity verification is in pipe_windows.go.
func VerifyPipeClient(conn net.Conn, helperPath string) error { return nil }
