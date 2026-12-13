// Command musemesh is the MuseMesh node tool. One binary, deployed on
// each Muse cloud computer; see docs/musemesh.md and
// docs/cloud-agent-design.md.
//
// Subcommands:
//
//	musemesh run                 run the node daemon (network+sentinel+local API)
//	musemesh knock --code XXX    pairing knock; blocks until approved in MB
//	musemesh set-key             read access key (and optional link secret)
//	                             from stdin, store encrypted; never argv
//	musemesh status              print local daemon /status, or offline state
//	musemesh version
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ASTACLE/MuseBridge/internal/musemesh"
)

func main() {
	log.SetFlags(log.LstdFlags)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(os.Args[2:])
	case "knock":
		err = cmdKnock(os.Args[2:])
	case "set-key":
		err = cmdSetKey(os.Args[2:])
	case "status":
		err = cmdStatus(os.Args[2:])
	case "version":
		fmt.Println("musemesh", musemesh.Version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "musemesh:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: musemesh <run|knock|set-key|status|version> [--home DIR]")
}

func loadHome(args []string, extra func(fs *flag.FlagSet)) (string, musemesh.Config, *flag.FlagSet, error) {
	fs := flag.NewFlagSet("musemesh", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "node state directory (default ~/.musemesh or $MUSEMESH_HOME)")
	if extra != nil {
		extra(fs)
	}
	if err := fs.Parse(args); err != nil {
		return "", musemesh.Config{}, fs, err
	}
	home, err := musemesh.HomeDir(*homeFlag)
	if err != nil {
		return "", musemesh.Config{}, fs, err
	}
	cfg, err := musemesh.LoadConfig(home)
	return home, cfg, fs, err
}

func cmdRun(args []string) error {
	home, cfg, _, err := loadHome(args, nil)
	if err != nil {
		return err
	}
	d, err := musemesh.NewDaemon(home, cfg, log.Default())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return d.Run(ctx)
}

func cmdKnock(args []string) error {
	var code string
	home, cfg, _, err := loadHome(args, func(fs *flag.FlagSet) {
		fs.StringVar(&code, "code", "", "one-time invite code from MuseBridge")
	})
	if err != nil {
		return err
	}
	if code == "" {
		return fmt.Errorf("--code is required")
	}
	_ = home
	mb := musemesh.NewMBClient(cfg.MBURL, func() string { return "" })
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	fmt.Println("musemesh: knocking, waiting for approval in MuseBridge...")
	res, err := mb.KnockWait(ctx, code, cfg.NodeName, cfg.Device)
	if err != nil {
		return err
	}
	fmt.Printf("musemesh: approved=%v network_enabled=%v gateway=%s\n", res.Approved, res.NetworkEnabled, res.Gateway)
	fmt.Println("musemesh: next:", res.Next)
	fmt.Println("musemesh: then store the access key via secure input: musemesh set-key (reads stdin)")
	return nil
}

// cmdSetKey reads secrets from stdin, one per line:
//
//	line 1: MuseBridge access key
//	line 2: link secret (optional; empty line keeps existing)
//
// Stdin keeps secrets out of argv, shell history, and logs. In the
// official flow the user pastes into Muse's secure dialog and the
// agent pipes it here without the value entering chat.
func cmdSetKey(args []string) error {
	home, _, _, err := loadHome(args, nil)
	if err != nil {
		return err
	}
	store := musemesh.NewIdentityStore(home)
	id, _ := store.Load() // zero value on first run
	scanner := bufio.NewScanner(os.Stdin)
	lines := []string{}
	for scanner.Scan() && len(lines) < 2 {
		lines = append(lines, strings.TrimSpace(scanner.Text()))
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(lines) == 0 || lines[0] == "" {
		return fmt.Errorf("no access key on stdin")
	}
	id.AccessKey = lines[0]
	if len(lines) > 1 && lines[1] != "" {
		id.LinkSecret = lines[1]
	}
	if id.ApprovedAt.IsZero() {
		id.ApprovedAt = time.Now()
	}
	if err := store.Save(id); err != nil {
		return err
	}
	fmt.Println("musemesh: identity stored encrypted at", home)
	return nil
}

func cmdStatus(args []string) error {
	_, cfg, _, err := loadHome(args, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + cfg.Listen + "/status")
	if err != nil {
		fmt.Println("musemesh: daemon not reachable on", cfg.Listen, "-", err)
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var pretty map[string]any
	if json.Unmarshal(data, &pretty) == nil {
		out, _ := json.MarshalIndent(pretty, "", "  ")
		fmt.Println(string(out))
		return nil
	}
	fmt.Println(string(data))
	return nil
}
