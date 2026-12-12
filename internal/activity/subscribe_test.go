package activity

import (
	"testing"
	"time"
)

func TestSubscribePushesOnChange(t *testing.T) {
	s := NewStore(t.TempDir())
	ch, cancel := s.Subscribe()
	defer cancel()
	s.SetReport(Report{TokenID: "t1", Project: "p", Doing: "d"})
	select {
	case v := <-ch:
		if v != s.Version() || v == 0 {
			t.Fatalf("version %d, store %d", v, s.Version())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no push within 2s")
	}
	cancel()
	s.SetReport(Report{TokenID: "t1", Project: "p", Doing: "d2"})
	select {
	case <-ch:
		t.Fatal("push after cancel")
	case <-time.After(100 * time.Millisecond):
	}
}
