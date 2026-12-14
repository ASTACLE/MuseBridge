package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Personal-hardcode guard (P1 item 7): production Go source
// must not carry one operator's public relay address, drive
// layout, or virtual-network host address as compiled-in
// values. Those are configuration (env / config.json /
// link-config.json). Subnet conventions stay allowed: the
// reserved relay address, node allocation range, network name.
// Test fixtures may use explicit addresses — they are inputs,
// not defaults — so only non-test source is scanned.
func TestNoPersonalHardcodesInSource(t *testing.T) {
	banned := []string{
		"129.225.",        // operator's public relay IPs
		`D:\Workspace`,    // operator's drive layout
		`"10.0.0.1"`,      // operator's MB virtual host as a value
		"10.0.0.1:",       // ... or host:port
		"defaultLinkPeer", // the removed compiled-in peer
	}
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(data), "\n") {
				for _, b := range banned {
					if strings.Contains(line, b) {
						t.Errorf("%s:%d: personal hardcode %q: %s", path, i+1, b, strings.TrimSpace(line))
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
