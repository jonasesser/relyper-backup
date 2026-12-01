// Relyper-owned: live progress of database and file restore tests, so the
// web UI and MCP can show what a running test does and why it failed.
package infra

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/pkg/restic"
)

// Kinds of restore tests.
const (
	TestDatabase = "database"
	TestFiles    = "files"
)

// Step states.
const (
	StepRunning = "running"
	StepOK      = "ok"
	StepFailed  = "failed"
)

// TestStep is one step of a restore test.
type TestStep struct {
	Time   string `json:"time"`
	Text   string `json:"text"`
	Detail string `json:"detail,omitempty"`
	State  string `json:"state"`
}

// TestRun is the latest restore test of an app (database) or plan (files)
// since the server started; Running is true while it is going on. It also
// covers tests that failed before a result could be stored (for example
// when there is no snapshot yet).
type TestRun struct {
	Kind     string     `json:"kind"`
	Target   string     `json:"target"`
	Trigger  string     `json:"trigger"`
	Started  string     `json:"started"`
	Finished string     `json:"finished,omitempty"`
	Running  bool       `json:"running"`
	OK       bool       `json:"ok"`
	Error    string     `json:"error,omitempty"`
	Steps    []TestStep `json:"steps"`
}

func (r *TestRun) copy() *TestRun {
	c := *r
	c.Steps = append([]TestStep(nil), r.Steps...)
	return &c
}

// maxSteps bounds the step log of one test.
const maxSteps = 200

// testLog records the steps of one running test. It implements
// dbdump.Progress.
type testLog struct {
	s   *Service
	key string
}

func testKey(kind, target string) string { return kind + ":" + target }

// beginTest registers a new run; it fails if a test of the same kind and
// target is still running.
func (s *Service) beginTest(kind, target, trigger string) (*testLog, error) {
	key := testKey(kind, target)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.runs[key]; r != nil && r.Running {
		if kind == TestDatabase {
			return nil, errors.New("a database restore test of this app is already running")
		}
		return nil, errors.New("a file restore test of this plan is already running")
	}
	if s.runs == nil {
		s.runs = map[string]*TestRun{}
	}
	s.runs[key] = &TestRun{Kind: kind, Target: target, Trigger: trigger, Started: fmtTime(time.Now()), Running: true, Steps: []TestStep{}}
	return &testLog{s: s, key: key}, nil
}

// LiveTest returns the latest run of a test kind for an app or plan, or nil.
func (s *Service) LiveTest(kind, target string) *TestRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.runs[testKey(kind, target)]; r != nil {
		return r.copy()
	}
	return nil
}

func (l *testLog) update(fn func(r *TestRun)) {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if r := l.s.runs[l.key]; r != nil {
		fn(r)
	}
}

// closeRunning marks a still running step with state.
func closeRunning(r *TestRun, state string) {
	if n := len(r.Steps); n > 0 && r.Steps[n-1].State == StepRunning {
		r.Steps[n-1].State = state
	}
}

func addStep(r *TestRun, st TestStep) {
	if len(r.Steps) >= maxSteps {
		return
	}
	r.Steps = append(r.Steps, st)
}

// Stage starts a new step; a still running previous step finished fine.
func (l *testLog) Stage(text string) {
	l.update(func(r *TestRun) {
		closeRunning(r, StepOK)
		addStep(r, TestStep{Time: fmtTime(time.Now()), Text: text, State: StepRunning})
	})
}

// Stagef is Stage with formatting.
func (l *testLog) Stagef(format string, a ...any) { l.Stage(fmt.Sprintf(format, a...)) }

// Done finishes the running step with a detail line.
func (l *testLog) Done(detail string) { l.finish(StepOK, detail) }

// Problem marks the running step as failed with the reason.
func (l *testLog) Problem(detail string) { l.finish(StepFailed, detail) }

// Result closes a running step fine and adds a finished step.
func (l *testLog) Result(ok bool, text, detail string) {
	state := StepOK
	if !ok {
		state = StepFailed
	}
	l.update(func(r *TestRun) {
		closeRunning(r, StepOK)
		addStep(r, TestStep{Time: fmtTime(time.Now()), Text: text, Detail: detail, State: state})
	})
}

// prefixed names the database in the stages of its verification.
type prefixed struct {
	l      *testLog
	prefix string
}

func (p prefixed) Stage(text string)   { p.l.Stage(p.prefix + text) }
func (p prefixed) Problem(text string) { p.l.Problem(text) }

func (l *testLog) finish(state, detail string) {
	l.update(func(r *TestRun) {
		n := len(r.Steps)
		if n == 0 || r.Steps[n-1].State != StepRunning {
			addStep(r, TestStep{Time: fmtTime(time.Now()), Text: detail, State: state})
			return
		}
		r.Steps[n-1].State = state
		if detail != "" {
			if r.Steps[n-1].Detail != "" {
				r.Steps[n-1].Detail += "; "
			}
			r.Steps[n-1].Detail += detail
		}
	})
}

// end closes the run with its outcome and returns the step log. An error
// is the reason the running step (and so the test) failed.
func (l *testLog) end(ok bool, err error) []TestStep {
	if err != nil {
		l.Problem(err.Error())
	}
	var steps []TestStep
	l.update(func(r *TestRun) {
		closeRunning(r, StepOK)
		if err != nil {
			r.Error = err.Error()
		}
		r.OK = ok && err == nil
		r.Running = false
		r.Finished = fmtTime(time.Now())
		steps = append([]TestStep(nil), r.Steps...)
	})
	return steps
}

// formatBytes renders a size for the step log like the web UI does, e.g.
// "1.5 KB" (1024 based).
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 3; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

// resticError describes a failed restic command by what restic printed
// (its last lines), not only by the shortened command line and exit code.
// restic does not print the repository password or the environment.
func resticError(err error) string {
	var out *restic.ErrorWithOutput
	if !errors.As(err, &out) {
		return firstLine(err.Error())
	}
	var lines []string
	for _, l := range strings.Split(out.Output, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	msg := strings.Join(lines, " / ")
	if len(msg) > 900 {
		msg = "…" + msg[len(msg)-900:]
	}
	if msg == "" {
		return "restic failed without output (" + firstLine(out.Err.Error()) + ")"
	}
	return "restic: " + msg + " (" + firstLine(out.Err.Error()) + ")"
}
