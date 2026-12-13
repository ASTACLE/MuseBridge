//go:build !windows

package onboard

func BundleDir() string               { return "" }
func InstallerDir() string            { return "" }
func EnsureMCP(string) bool           { return false }
func EnsureMCPAt(string, string) bool { return false }
func StartInstallerUpdate(dataDir, workspace string) InstallerState {
	st := LoadInstallerState(dataDir)
	st.Status = "error"
	st.Message = "安装器只支持 Windows"
	return st
}
func StopManagedMCP() {}
