package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// layout builds a deploy root with release dirs and a pointer,
// mirroring scripts/deploy.ps1 output.
func layout(t *testing.T, withExe ...string) (root string, dirs map[string]string) {
	t.Helper()
	root = t.TempDir()
	dirs = map[string]string{}
	for _, name := range []string{"release/MuseBridge-v2", "release/MuseBridge-v1", "release"} {
		d := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		dirs[name] = d
	}
	for _, name := range withExe {
		if err := os.WriteFile(filepath.Join(dirs[name], appExeName), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(pointer{
		Version: "v2",
		Dir:     dirs["release/MuseBridge-v2"],
		Prev:    dirs["release/MuseBridge-v1"],
	})
	if err := os.WriteFile(filepath.Join(root, "current.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return root, dirs
}

func fakeStarter(results map[string]error, started *[]string) starter {
	return func(exe, dir string) (<-chan error, error) {
		*started = append(*started, dir)
		done := make(chan error, 1)
		if err, ok := results[dir]; ok {
			done <- err // exits immediately
		}
		// No entry: still running when grace expires.
		return done, nil
	}
}

func TestPointerOrderAndLaunch(t *testing.T) {
	root, dirs := layout(t, "release/MuseBridge-v2", "release/MuseBridge-v1")
	var started []string
	code := run(options{
		pointerPath: filepath.Join(root, "current.json"),
		exeDir:      dirs["release"],
		grace:       20 * time.Millisecond,
		logPath:     filepath.Join(root, "launcher.log"),
	}, fakeStarter(nil, &started))
	if code != 0 || len(started) != 1 || started[0] != dirs["release/MuseBridge-v2"] {
		t.Fatalf("code=%d started=%v", code, started)
	}
	log, err := os.ReadFile(filepath.Join(root, "launcher.log"))
	if err != nil || !strings.Contains(string(log), "MuseBridge-v2") {
		t.Fatalf("log missing launch record: %v %q", err, log)
	}
}

func TestFallsBackToPrevOnQuickNonzeroExit(t *testing.T) {
	root, dirs := layout(t, "release/MuseBridge-v2", "release/MuseBridge-v1")
	var started []string
	code := run(options{
		pointerPath: filepath.Join(root, "current.json"),
		exeDir:      dirs["release"],
		grace:       time.Second,
		logPath:     filepath.Join(root, "launcher.log"),
	}, fakeStarter(map[string]error{
		dirs["release/MuseBridge-v2"]: errors.New("exit status 1"),
	}, &started))
	if code != 0 || len(started) != 2 || started[1] != dirs["release/MuseBridge-v1"] {
		t.Fatalf("code=%d started=%v", code, started)
	}
}

func TestFallsBackWhenCurrentExeMissing(t *testing.T) {
	root, dirs := layout(t, "release/MuseBridge-v1")
	var started []string
	code := run(options{
		pointerPath: filepath.Join(root, "current.json"),
		exeDir:      dirs["release"],
		grace:       20 * time.Millisecond,
		logPath:     filepath.Join(root, "launcher.log"),
	}, fakeStarter(nil, &started))
	if code != 0 || len(started) != 1 || started[0] != dirs["release/MuseBridge-v1"] {
		t.Fatalf("code=%d started=%v", code, started)
	}
}

func TestDirOverrideTrialBeatsPointer(t *testing.T) {
	root, dirs := layout(t, "release/MuseBridge-v2", "release/MuseBridge-v1")
	var started []string
	code := run(options{
		pointerPath: filepath.Join(root, "current.json"),
		dirOverride: dirs["release/MuseBridge-v1"],
		exeDir:      dirs["release"],
		grace:       20 * time.Millisecond,
		logPath:     filepath.Join(root, "launcher.log"),
	}, fakeStarter(nil, &started))
	if code != 0 || len(started) != 1 || started[0] != dirs["release/MuseBridge-v1"] {
		t.Fatalf("code=%d started=%v", code, started)
	}
}

func TestPointerOutsideRootRejected(t *testing.T) {
	root, dirs := layout(t, "release/MuseBridge-v1")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, appExeName), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(pointer{Version: "evil", Dir: outside, Prev: dirs["release/MuseBridge-v1"]})
	if err := os.WriteFile(filepath.Join(root, "current.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var started []string
	code := run(options{
		pointerPath: filepath.Join(root, "current.json"),
		exeDir:      dirs["release"],
		grace:       20 * time.Millisecond,
		logPath:     filepath.Join(root, "launcher.log"),
	}, fakeStarter(nil, &started))
	if code != 0 || len(started) != 1 || started[0] != dirs["release/MuseBridge-v1"] {
		t.Fatalf("code=%d started=%v", code, started)
	}
}

func TestFlatInstallSiblingFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, appExeName), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	var started []string
	code := run(options{
		exeDir:  dir,
		grace:   20 * time.Millisecond,
		logPath: filepath.Join(dir, "launcher.log"),
	}, fakeStarter(nil, &started))
	if code != 0 || len(started) != 1 || started[0] != dir {
		t.Fatalf("code=%d started=%v", code, started)
	}
}

func TestAllCandidatesFail(t *testing.T) {
	root, dirs := layout(t) // no exe anywhere
	var started []string
	code := run(options{
		pointerPath: filepath.Join(root, "current.json"),
		exeDir:      dirs["release"],
		grace:       20 * time.Millisecond,
		logPath:     filepath.Join(root, "launcher.log"),
	}, fakeStarter(nil, &started))
	if code != 1 || len(started) != 0 {
		t.Fatalf("code=%d started=%v", code, started)
	}
}
