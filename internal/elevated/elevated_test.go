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
