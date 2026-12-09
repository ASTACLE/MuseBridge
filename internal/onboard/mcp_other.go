//go:build !windows

package onboard

func BundleDir() string     { return "" }
func EnsureMCP(string) bool { return false }
