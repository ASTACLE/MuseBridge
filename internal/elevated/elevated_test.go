package elevated

import "testing"

func TestValidate(t *testing.T) {
	if Validate(Request{Action: "shell", Name: "x", Purpose: "p"}) == nil {
		t.Fatal("whitelist")
	}
	if Validate(Request{Action: "firewall-allow", Name: "MB", Port: 18080, Protocol: "TCP", Purpose: "p"}) != nil {
		t.Fatal("valid")
	}
}
func TestArgsRoundTrip(t *testing.T) {
	want := Request{Action: "firewall-allow", Name: "MB Test Rule", Port: 18081, Protocol: "TCP", Purpose: "p"}
	got, err := ParseArgs(Args(want))
	if err != nil {
		t.Fatal(err)
	}
	if got.Action != want.Action || got.Name != want.Name || got.Port != want.Port || got.Protocol != want.Protocol {
		t.Fatalf("round trip changed request: %+v", got)
	}
	// Service actions have no protocol; Args must not emit an
	// empty string (PowerShell drops those) and ParseArgs must
	// restore it.
	svc := Request{Action: "service-start", Name: "Spooler", Purpose: "p"}
	for _, a := range Args(svc) {
		if a == "" {
			t.Fatal("Args emitted empty string")
		}
	}
	gotSvc, err := ParseArgs(Args(svc))
	if err != nil || gotSvc.Protocol != "" || gotSvc.Name != "Spooler" {
		t.Fatalf("service round trip: %+v %v", gotSvc, err)
	}
	// Hand-crafted command lines get no more than the whitelist.
	for _, args := range [][]string{
		{"shell", "x", "0", ""},
		{"firewall-allow", "x", "99999", "TCP"},
		{"firewall-allow", "x", "80", "SCTP"},
		{"firewall-allow", "x;calc", "80", "TCP"},
		{"service-start", "Spooler"},
		{"service-start", "Spooler", "notaport", ""},
	} {
		if _, err := ParseArgs(args); err == nil {
			t.Fatalf("ParseArgs(%q) accepted", args)
		}
	}
}
func TestStore(t *testing.T) {
	s := NewStore()
	r, _ := s.Create(Request{Action: "service-start", Name: "Spooler", Purpose: "p"})
	if _, e := s.Decide(r.ID, true); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Decide(r.ID, true); e == nil {
		t.Fatal("double")
	}
}

func TestStorePersistsPending(t *testing.T) {
	dir := t.TempDir()
	s := NewStoreAt(dir)
	r, err := s.Create(Request{Action: "firewall-allow", Name: "MB-Test", Port: 18081, Protocol: "TCP", Purpose: "p"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulated restart: pending request must come back.
	s2 := NewStoreAt(dir)
	got := s2.List()
	if len(got) != 1 || got[0].ID != r.ID || got[0].Status != "pending" {
		t.Fatalf("pending lost across restart: %+v", got)
	}
	// Once decided it must not resurrect.
	if _, e := s2.Decide(r.ID, false); e != nil {
		t.Fatal(e)
	}
	if got := NewStoreAt(dir).List(); len(got) != 0 {
		t.Fatalf("decided request resurrected: %+v", got)
	}
}
