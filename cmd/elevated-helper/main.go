package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/elevated"
	"github.com/ASTACLE/MuseBridge/internal/procwin"
)

// The approved request arrives as command-line arguments, fixed
// at process creation. It used to arrive via a predictable temp
// file that a same-user process could swap while the UAC prompt
// waited, changing what the user had actually approved.
func main() {
	if len(os.Args) > 1 && os.Args[1] == "diagnose" {
		os.Exit(runDiagnose(os.Args[1:]))
	}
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

// tailBuffer keeps only the last cap bytes (USN journals are
// huge; the recent tail is what diagnosis needs) and counts the
// total so truncation can be disclosed honestly.
type tailBuffer struct {
	buf   bytes.Buffer
	total int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.total += len(p)
	t.buf.Write(p)
	if t.buf.Len() > elevated.MaxOutputBytes {
		b := t.buf.Bytes()
		t.buf.Reset()
		t.buf.Write(b[len(b)-elevated.MaxOutputBytes:])
	}
	return len(p), nil
}

// runDiagnose executes one whitelisted read-only template and
// writes "<nonce>\n<bounded output>" to the gateway's pipe. It
// never writes files, registry, or service state; the template
// table in internal/elevated is the entire capability.
func runDiagnose(args []string) int {
	r, err := elevated.ParseDiagnoseArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	name, targs := elevated.Template(r)
	ctx, cancel := context.WithTimeout(context.Background(),
		elevated.DiagnoseTimeoutSec*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, targs...)
	// Pin lookup surfaces: absolute template paths plus a
	// system-only PATH/PSModulePath, so a same-user pre-planted
	// module or PATH entry cannot ride the approved elevation.
	cmd.Env = []string{
		`SystemRoot=C:\Windows`,
		`PATH=C:\Windows\System32;C:\Windows\System32\WindowsPowerShell\v1.0`,
		`PSModulePath=C:\Windows\System32\WindowsPowerShell\v1.0\Modules`,
	}
	procwin.Hide(cmd)
	var out tailBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	runErr := cmd.Run()
	result := out.buf.String()
	if out.total > elevated.MaxOutputBytes {
		result = fmt.Sprintf("[已截断：原始约 %d KB，只回最后 %d KB；缩小范围再查明细]\n%s",
			out.total/1024, elevated.MaxOutputBytes/1024, result)
	}
	if ctx.Err() == context.DeadlineExceeded {
		result += fmt.Sprintf("\n[超时 %ds 已终止]", elevated.DiagnoseTimeoutSec)
	} else if runErr != nil {
		result += "\n[命令退出：" + runErr.Error() + "]"
	}
	conn, err := elevated.DialPipe(elevated.ResultPipeName)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = conn.Close() }()
	status := "OK"
	if runErr != nil {
		status = "FAIL"
	}
	if _, err := conn.Write([]byte(status + "\n" + result)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if runErr != nil {
		return 1
	}
	return 0
}
