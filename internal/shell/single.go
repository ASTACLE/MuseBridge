package shell

import (
	"github.com/egoist/mygo"
)

// RequestSingleInstance takes the single-instance lock. It returns false
// when another MuseBridge is already running: the command line has been
// handed to that instance (which shows its window via OnSecondInstance),
// and this process should exit.
//
// This uses MyGo's own file-lock mechanism instead of the lock port
// (127.0.0.1:18091) the design doc proposed: same guarantee, no port to
// keep free, no conflict with anything else. Port 18091 stays unused.
func RequestSingleInstance() bool {
	return mygo.App.RequestSingleInstanceLock()
}
