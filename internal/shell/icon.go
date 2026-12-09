package shell

import _ "embed"

//go:embed tray.png
var trayPNG []byte

// trayIcon returns the tray icon PNG bytes.
func trayIcon() []byte {
	return trayPNG
}
