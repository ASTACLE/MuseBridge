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
