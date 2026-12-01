// Relyper-owned tests for the live restore test log.
package infra

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/garethgeorge/backrest/pkg/restic"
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
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 1536: "1.5 KB", 5 << 20: "5.0 MB"} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestResticError(t *testing.T) {
	err := &restic.CmdError{Command: `"/usr/local/bin/restic dump 9a2c /data/re..."`, Err: &restic.ErrorWithOutput{
		Err:    errors.New("exit status 1"),
		Output: "repository 1234 opened\n\nLoad(<data/abc>, 0, 0) failed: 421 Too many connections\nFatal: cannot dump file: unexpected EOF\n",
	}}
	got := resticError(err)
	if !strings.Contains(got, "421 Too many connections") || !strings.Contains(got, "Fatal: cannot dump file") || !strings.Contains(got, "exit status 1") {
		t.Fatalf("got %q", got)
	}
	if got := resticError(errors.New("plain\nsecond")); got != "plain" {
		t.Fatalf("plain error: %q", got)
	}
}

// A test cut off by a restart shows up as interrupted, not as running.
func TestInterruptedByRestart(t *testing.T) {
	dir := t.TempDir()
	s := &Service{d: Deps{DataDir: dir}}
	lg, _ := s.beginTest(TestDatabase, "compose:x", "schedule")
	lg.Stage("downloading the dump")
	if _, err := os.Stat(filepath.Join(dir, "relyper-running-tests.json")); err != nil {
		t.Fatalf("running test not saved: %v", err)
	}
	// "Restart": a new service on the same data directory.
	s2 := &Service{d: Deps{DataDir: dir}}
	s2.loadInterrupted()
	r := s2.LiveTest(TestDatabase, "compose:x")
	if r == nil || r.Running || r.OK || !strings.Contains(r.Error, "restarted") || r.Steps[0].State != StepFailed {
		t.Fatalf("after restart: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "relyper-running-tests.json")); !os.IsNotExist(err) {
		t.Fatal("marker file not removed")
	}
	// A test that ends normally leaves no marker.
	lg.end(true, nil)
	if _, err := os.Stat(filepath.Join(dir, "relyper-running-tests.json")); !os.IsNotExist(err) {
		t.Fatal("marker file left after the end")
	}
}
