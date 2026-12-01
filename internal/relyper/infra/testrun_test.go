// Relyper-owned tests for the live restore test log.
package infra

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTestLogSteps(t *testing.T) {
	s := &Service{}
	lg, err := s.beginTest(TestFiles, "p1", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.beginTest(TestFiles, "p1", "manual"); err == nil {
		t.Fatal("second start while running must fail")
	}
	if _, err := s.beginTest(TestDatabase, "p1", "manual"); err != nil {
		t.Fatalf("other kind must not be blocked: %v", err)
	}
	lg.Stage("one")
	lg.Done("detail")
	lg.Stage("two")
	lg.Stage("three")
	lg.Problem("broken")
	lg.Stage("four")
	live := s.LiveTest(TestFiles, "p1")
	if !live.Running || len(live.Steps) != 4 || live.Steps[3].State != StepRunning {
		t.Fatalf("running: %+v", live)
	}
	steps := lg.end(false, nil)
	want := []string{StepOK, StepOK, StepFailed, StepOK}
	for i, st := range steps {
		if st.State != want[i] {
			t.Fatalf("step %d %q: %s, want %s", i, st.Text, st.State, want[i])
		}
	}
	if steps[0].Detail != "detail" || steps[2].Detail != "broken" {
		t.Fatalf("details: %+v", steps)
	}
	live = s.LiveTest(TestFiles, "p1")
	if live.Running || live.OK || live.Finished == "" {
		t.Fatalf("finished: %+v", live)
	}
	if _, err := s.beginTest(TestFiles, "p1", "manual"); err != nil {
		t.Fatalf("new run after the end: %v", err)
	}
	if got := s.LiveTest(TestFiles, "p1"); len(got.Steps) != 0 || !got.Running {
		t.Fatalf("a new run starts empty: %+v", got)
	}
}

func TestTestLogEndWithError(t *testing.T) {
	s := &Service{}
	lg, _ := s.beginTest(TestDatabase, "compose:x", "manual")
	lg.Stage("finding the snapshot")
	steps := lg.end(false, errors.New("no snapshot yet"))
	if len(steps) != 1 || steps[0].State != StepFailed || steps[0].Detail != "no snapshot yet" {
		t.Fatalf("steps: %+v", steps)
	}
	if r := s.LiveTest(TestDatabase, "compose:x"); r.Error != "no snapshot yet" || r.OK {
		t.Fatalf("run: %+v", r)
	}
}

// A test that fails before a result can be stored is still visible.
func TestVerifyAppEarlyFailureIsVisible(t *testing.T) {
	s := &Service{}
	if _, err := s.VerifyApp(context.Background(), "compose:x", "manual", "t"); err == nil {
		t.Fatal("expected an error without docker")
	}
	r := s.LiveTest(TestDatabase, "compose:x")
	if r == nil || r.Running || r.OK || !strings.Contains(r.Error, "docker") || len(r.Steps) != 1 || r.Steps[0].State != StepFailed {
		t.Fatalf("live: %+v", r)
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 1500: "1.5 kB", 2_500_000: "2.5 MB"} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
