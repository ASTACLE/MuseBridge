package main

import (
	"encoding/json"
	"fmt"
	"github.com/ASTACLE/MuseBridge/internal/elevated"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
	"os"
	"os/exec"
	"strconv"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: elevated-helper request.json")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var r elevated.Request
	if err := json.Unmarshal(data, &r); err != nil {
		panic(err)
	}
	if err := elevated.Validate(r); err != nil {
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
