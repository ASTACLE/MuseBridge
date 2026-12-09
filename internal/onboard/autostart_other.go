//go:build !windows

package onboard

// Autostart is Windows-only in v0.3.0.
func AutostartEnabled() bool  { return false }
func SetAutostart(bool) error { return nil }
