package gateway

import (
	"errors"
	"strings"
	"testing"
)

// The reported network switch is what persisted, not what was
// requested; every setter failure is named.
func TestPersistPairingProfileReportsActual(t *testing.T) {
	boom := errors.New("disk full")
	fail := func() error { return boom }
	ok := func() error { return nil }

	enabled, failures := persistPairingProfile(ok, ok, fail, true)
	if enabled {
		t.Fatal("network save failed but reported enabled")
	}
	if len(failures) != 1 || !strings.Contains(failures[0], "组网开关没存上") {
		t.Fatalf("want one network failure, got %v", failures)
	}

	enabled, failures = persistPairingProfile(fail, fail, ok, true)
	if !enabled || len(failures) != 2 {
		t.Fatalf("enabled=%v failures=%v", enabled, failures)
	}

	enabled, failures = persistPairingProfile(nil, nil, nil, false)
	if enabled || len(failures) != 0 {
		t.Fatalf("nothing requested: enabled=%v failures=%v", enabled, failures)
	}

	enabled, failures = persistPairingProfile(nil, nil, nil, true)
	if enabled || len(failures) != 1 {
		t.Fatalf("wanted network but no setter: enabled=%v failures=%v", enabled, failures)
	}
}
