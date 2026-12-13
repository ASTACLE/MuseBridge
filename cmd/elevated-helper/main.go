package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"

	"github.com/ASTACLE/MuseBridge/internal/elevated"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
)

// The approved request arrives as command-line arguments, fixed
// at process creation. It used to arrive via a predictable temp
// file that a same-user process could swap while the UAC prompt
// waited, changing what the user had actually approved.
func main() {
	r, err := elevated.ParseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var cmd *exec.Cmd
	switch r.Action {
	case "firewall-allow":
		cmd = exec.Command("netsh", "advfirewall", "firewall", "add", "rule", "name="+r.Name, "dir=in", "action=allow", "protocol="+r.Protocol, "localport="+strconv.Itoa(r.Port))
	case "firewall-remove":
		cmd = exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+r.Name)
	case "service-start":
		cmd = exec.Command("sc.exe", "start", r.Name)
	case "service-stop":
		cmd = exec.Command("sc.exe", "stop", r.Name)
	case "service-restart":
		cmd = exec.Command("powershell", "-NoProfile", "-Command", "Restart-Service -Name $args[0]", r.Name)
	}
	procwin.Hide(cmd) // helper runs hidden; its children must not flash either
	out, err := cmd.CombinedOutput()
	fmt.Print(string(out))
	if err != nil {
		os.Exit(1)
	}
}
