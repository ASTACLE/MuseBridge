package gateway

import (
	"strings"
	"testing"

	"github.com/ASTACLE/MuseBridge/internal/elevated"
)

// The approved request must travel as arguments, not through a
// temp file that could be swapped while UAC waits.
func TestElevatedCommandPassesArgsNotTempFile(t *testing.T) {
	req := elevated.Request{ID: "el_abc", Action: "firewall-allow", Name: "MB Test", Port: 18081, Protocol: "TCP"}
	cmd := elevatedCommand(`C:\MB\musebridge-elevated.exe`, req)
	for _, want := range []string{"-Verb RunAs", "'firewall-allow'", "'MB Test'", "'18081'", "'TCP'"} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("command missing %s: %s", want, cmd)
		}
	}
	for _, banned := range []string{".json", "mb-elev-", "Temp"} {
		if strings.Contains(cmd, banned) {
			t.Fatalf("command still references %s: %s", banned, cmd)
		}
	}
}

func TestPsQuoteEscapesSingleQuotes(t *testing.T) {
	if got := psQuote("a'b"); got != "'a''b'" {
		t.Fatalf("psQuote = %s", got)
	}
}
