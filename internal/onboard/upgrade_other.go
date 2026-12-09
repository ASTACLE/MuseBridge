//go:build !windows

package onboard

func UpgradeState() string    { return "idle" }
func StartUpgradeMCP() string { return "error: unsupported" }
