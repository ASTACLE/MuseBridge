//go:build !windows

package exec

import (
	"errors"
	"io"
)

// Run is unavailable off Windows: there is no Job Object anywhere
// else, and the gateway must refuse execution rather than silently
// run a bare command.
func Run(root, cwd string, program string, args []string, stdout, stderr io.Writer) (int, error) {
	return 0, errors.New("process runner is not available on this platform")
}
