package policy

import "testing"

// Approvals leaving/entering the manager must be deep copies:
// Request.Args, Decision.Reasons and DecidedAt are reference
// fields a shallow copy shares with the stored approval.
func TestApprovalCloneIsolation(t *testing.T) {
	m := NewManager()
	req := Request{Tool: "exec", Program: "git", Args: []string{"push"}, TokenID: "tok1"}
	dec := Decision{Verdict: Ask, Reasons: []string{"要联网"}}
	a := m.RequestApproval(req, dec)

	// Mutating the caller's inputs after the fact must not
	// rewrite the stored approval (payload binding relies on it).
	req.Args[0] = "status"
	dec.Reasons[0] = "改了"
	// Mutating the returned copy must not either.
	a.Request.Args[0] = "pull"
	a.Decision.Reasons[0] = "也改了"

	got, ok := m.Get(a.ID)
	if !ok {
		t.Fatal("approval missing")
	}
	if got.Request.Args[0] != "push" || got.Decision.Reasons[0] != "要联网" {
		t.Fatalf("stored approval mutated through a copy: %+v", got)
	}

	decided, err := m.Decide(a.ID, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if decided.DecidedAt == nil {
		t.Fatal("DecidedAt missing")
	}
	*decided.DecidedAt = decided.DecidedAt.AddDate(1, 0, 0)
	again, _ := m.Get(a.ID)
	if again.DecidedAt == nil || again.DecidedAt.Equal(*decided.DecidedAt) {
		t.Fatalf("DecidedAt shared with stored approval: %v vs %v", again.DecidedAt, decided.DecidedAt)
	}

	for _, p := range m.Pending() {
		p.Request.Args[0] = "x"
	}
}
