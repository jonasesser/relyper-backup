package approval

import (
	"testing"
	"time"
)

func TestApproveRunsRunner(t *testing.T) {
	s := NewStore()
	r, err := s.Create("tool", "h", "{}", "sum", nil, "tok", "name")
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{})
	s.SetRunner(r.ID, func() (int64, any, error) { close(ran); return 7, "res", nil })
	if _, _, ok := s.Executed(r.ID, "tool", "h", "tok"); ok {
		t.Fatal("executed before approval")
	}
	got, err := s.Decide(r.ID, true, "jonas", "")
	if err != nil || got.Status != StatusRunning {
		t.Fatalf("decide: %v %v", got, err)
	}
	select {
	case <-ran:
	case <-time.After(time.Second):
		t.Fatal("runner did not run")
	}
	var ex *Execution
	for i := 0; i < 100; i++ {
		_, ex, _ = s.Executed(r.ID, "tool", "h", "tok")
		if ex != nil && ex.Done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ex == nil || !ex.Done || ex.OperationID != 7 || ex.Result != "res" {
		t.Fatalf("execution %+v", ex)
	}
	if g := s.Get(r.ID); g.Status != StatusUsed || g.OperationID != 7 {
		t.Fatalf("after run: %+v", g)
	}
	if _, _, ok := s.Executed(r.ID, "tool", "other", "tok"); ok {
		t.Fatal("other parameters see the execution")
	}
	if _, _, ok := s.Executed(r.ID, "tool", "h", "other-token"); ok {
		t.Fatal("other token sees the execution")
	}
	if _, err := s.Consume(r.ID, "tool", "h", "tok"); err != ErrUsed {
		t.Fatalf("consume after run: %v", err)
	}
}

func TestDenyDropsRunner(t *testing.T) {
	s := NewStore()
	r, _ := s.Create("tool", "h", "{}", "sum", nil, "tok", "name")
	s.SetRunner(r.ID, func() (int64, any, error) { t.Error("ran after deny"); return 0, nil, nil })
	if _, err := s.Decide(r.ID, false, "jonas", "no"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
}
