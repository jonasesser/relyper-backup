// Relyper-owned: when the automatic restore tests run, and the overview of
// all restore tests (relyper #99).
package infra

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/relyper/dbdump"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// retestGap is the shortest time between two automatic tests of the same
// app or plan. Database dumps are tested again once a newer snapshot exists
// (so normally after every daily backup); a failed test of either kind is
// repeated after this gap.
const retestGap = 20 * time.Hour

// NextTest says when the next automatic restore test runs. At is the
// earliest time (now or earlier: within the next hour). With AfterBackup the
// test waits for a new snapshot, and At is when it runs anyway.
type NextTest struct {
	At          string `json:"at"`
	AfterBackup bool   `json:"after_backup,omitempty"`
}

func (n NextTest) due(now time.Time) bool {
	t, err := time.Parse(time.RFC3339, n.At)
	return err != nil || !now.Before(t)
}

// nextTest computes the next automatic test from the last one. newer: a
// snapshot exists that the last test did not use; followSnapshots: test
// every new snapshot (database dumps) instead of only every interval.
func nextTest(last string, ok, newer, followSnapshots bool, interval time.Duration, now time.Time) NextTest {
	t, err := time.Parse(time.RFC3339, last)
	if err != nil {
		return NextTest{At: fmtTime(now)}
	}
	latest := t.Add(interval)
	if !ok || (followSnapshots && newer) {
		at := t.Add(retestGap)
		if latest.Before(at) {
			at = latest
		}
		return NextTest{At: fmtTime(at)}
	}
	return NextTest{At: fmtTime(latest), AfterBackup: followSnapshots}
}

// usedSnapshot reports whether a database test used the snapshot.
func usedSnapshot(r VerifyRecord, id string) bool {
	if r.SnapshotID == id {
		return true
	}
	for _, s := range r.Snapshots {
		if s.SnapshotID == id {
			return true
		}
	}
	return false
}

func (s *Service) nextDatabaseTest(appID string, sources []verifySource, now time.Time) NextTest {
	v := s.store.verifications(appID)
	if len(v) == 0 {
		return NextTest{At: fmtTime(now)}
	}
	newer := false
	for _, src := range sources {
		if !usedSnapshot(v[0], src.run.snapshot.Id) {
			newer = true
		}
	}
	return nextTest(v[0].Time, v[0].OK, newer, true, s.s.VerifyInterval, now)
}

func (s *Service) nextFileTest(planID string, now time.Time) NextTest {
	t := s.store.restoreTests(planID)
	if len(t) == 0 {
		return NextTest{At: fmtTime(now)}
	}
	return nextTest(t[0].Time, t[0].OK, false, false, s.s.VerifyInterval, now)
}

// NextDatabaseTest returns when the next automatic database restore test of
// an app runs, or nil if none is planned (automatic tests off, no Docker, or
// no snapshot with dumps of the app).
func (s *Service) NextDatabaseTest(ctx context.Context, appID string) *NextTest {
	if appID == "" || s.s.VerifyInterval <= 0 || s.docker == nil {
		return nil
	}
	cfg, err := s.cfg()
	if err != nil {
		return nil
	}
	src, _ := s.verifySources(ctx, cfg, appID)
	if len(src) == 0 {
		return nil
	}
	n := s.nextDatabaseTest(appID, src, time.Now())
	return &n
}

// NextFileTest returns when the next automatic file restore test of a plan
// runs, or nil if none is planned.
func (s *Service) NextFileTest(planID string) *NextTest {
	if planID == "" || s.s.VerifyInterval <= 0 {
		return nil
	}
	cfg, err := s.cfg()
	if err != nil {
		return nil
	}
	p := s.plan(cfg, planID)
	if p == nil || p.GetSchedule().GetDisabled() || s.planRun(cfg, planID).snapshot == nil {
		return nil
	}
	n := s.nextFileTest(planID, time.Now())
	return &n
}

// TestSummary is the outcome of one stored restore test, without its steps.
type TestSummary struct {
	Time         string   `json:"time"`
	OK           bool     `json:"ok"`
	Error        string   `json:"error,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	Summary      string   `json:"summary"`
	SnapshotTime string   `json:"snapshot_time,omitempty"`
	Trigger      string   `json:"trigger"`
}

// AppRef names an app.
type AppRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TestOverviewRow is the restore test of one app (database) or plan (files).
type TestOverviewRow struct {
	Kind    string       `json:"kind"`   // database, files
	Target  string       `json:"target"` // app ID or plan ID
	Name    string       `json:"name"`
	Apps    []AppRef     `json:"apps"` // the apps it covers
	Running bool         `json:"running"`
	Last    *TestSummary `json:"last,omitempty"`
	// History is the outcome of the earlier stored tests, newest first.
	History []TestSummary `json:"history"`
	Next    *NextTest     `json:"next,omitempty"`
}

// TestOverview lists all restore tests, failed and not yet run first.
type TestOverview struct {
	IntervalDays int               `json:"interval_days"`
	RetestHours  int               `json:"retest_hours"`
	Tests        []TestOverviewRow `json:"tests"`
}

func dbSummaryOf(r VerifyRecord) TestSummary {
	return TestSummary{Time: r.Time, OK: r.OK, Error: r.Error, Warnings: r.Warnings, Summary: verifySummary(&r), SnapshotTime: r.SnapshotTime, Trigger: r.Trigger}
}

func fileSummaryOf(r RestoreTestRecord) TestSummary {
	return TestSummary{Time: r.Time, OK: r.OK, Error: r.Error, Warnings: r.Warnings, Summary: restoreSummary(&r), SnapshotTime: r.SnapshotTime, Trigger: r.Trigger}
}

// RestoreTestOverview lists the database restore test of every app whose
// dumps are in a snapshot, and the file restore test of every plan that
// backs up an app.
func (s *Service) RestoreTestOverview(ctx context.Context) (*TestOverview, error) {
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	cov, err := s.Coverage(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	auto := s.s.VerifyInterval > 0
	out := &TestOverview{IntervalDays: int(s.s.VerifyInterval.Hours() / 24), RetestHours: int(retestGap.Hours()), Tests: []TestOverviewRow{}}
	planApps := map[string][]AppRef{}
	for _, a := range cov.Apps {
		if a.Kind == discovery.KindGroup {
			continue
		}
		for _, p := range a.Plans {
			planApps[p] = append(planApps[p], AppRef{ID: a.App, Name: a.Name})
		}
		recs := s.store.verifications(a.App)
		var src []verifySource
		if a.Protection != ProtSkipped && hasSupportedDB(&a) {
			src, _ = s.verifySources(ctx, cfg, a.App)
		}
		if len(src) == 0 && len(recs) == 0 {
			continue
		}
		row := TestOverviewRow{Kind: TestDatabase, Target: a.App, Name: a.Name, Apps: []AppRef{{ID: a.App, Name: a.Name}}, History: []TestSummary{}}
		for i, r := range recs {
			if i == 0 {
				sum := dbSummaryOf(r)
				row.Last = &sum
			} else {
				row.History = append(row.History, dbSummaryOf(r))
			}
		}
		if live := s.LiveTest(TestDatabase, a.App); live != nil && live.Running {
			row.Running = true
		}
		if auto && s.docker != nil && len(src) > 0 {
			n := s.nextDatabaseTest(a.App, src, now)
			row.Next = &n
		}
		out.Tests = append(out.Tests, row)
	}
	for _, p := range cfg.Plans {
		apps := planApps[p.Id]
		if appID, _ := HookApp(p); len(apps) == 0 && appID == "" {
			continue
		}
		recs := s.store.restoreTests(p.Id)
		hasSnap := s.planRun(cfg, p.Id).snapshot != nil
		if !hasSnap && len(recs) == 0 {
			continue
		}
		row := TestOverviewRow{Kind: TestFiles, Target: p.Id, Name: p.Id, Apps: apps, History: []TestSummary{}}
		if row.Apps == nil {
			row.Apps = []AppRef{}
		}
		for i, r := range recs {
			if i == 0 {
				sum := fileSummaryOf(r)
				row.Last = &sum
			} else {
				row.History = append(row.History, fileSummaryOf(r))
			}
		}
		if live := s.LiveTest(TestFiles, p.Id); live != nil && live.Running {
			row.Running = true
		}
		if auto && hasSnap && !p.GetSchedule().GetDisabled() {
			n := s.nextFileTest(p.Id, now)
			row.Next = &n
		}
		out.Tests = append(out.Tests, row)
	}
	rank := func(r TestOverviewRow) int {
		switch {
		case r.Running:
			return 0
		case r.Last != nil && !r.Last.OK:
			return 1
		case r.Last == nil:
			return 2
		case len(r.Last.Warnings) > 0:
			return 3
		}
		return 4
	}
	sort.SliceStable(out.Tests, func(i, j int) bool {
		a, b := out.Tests[i], out.Tests[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.Kind != b.Kind {
			return a.Kind == TestDatabase
		}
		return a.Name < b.Name
	})
	return out, nil
}

// backupWindow: an automatic test does not start when an operation of the
// same repository runs or is due within this time (relyper #100). A test
// reads with a shared lock for many minutes on slow storage; the forget
// after a backup needs the repository alone.
const backupWindow = time.Hour

// repoBusy reports whether an operation (backup, forget, prune, check) of a
// repository runs now or is scheduled within backupWindow.
func (s *Service) repoBusy(cfg *v1.Config, repoID string, now time.Time) bool {
	if s.d.OpLog == nil {
		return false
	}
	var guid string
	for _, r := range cfg.Repos {
		if r.Id == repoID {
			guid = r.Guid
		}
	}
	if guid == "" {
		return false
	}
	limit := now.Add(backupWindow).UnixMilli()
	busy := false
	q := oplog.Query{}.SetInstanceID(cfg.Instance).SetRepoGUID(guid).SetReversed(true).SetLimit(200)
	_ = s.d.OpLog.Query(q, func(op *v1.Operation) error {
		switch op.Status {
		case v1.OperationStatus_STATUS_INPROGRESS:
			busy = true
		case v1.OperationStatus_STATUS_PENDING:
			if op.UnixTimeStartMs <= limit {
				busy = true
			}
		}
		if busy {
			return errStopQuery
		}
		return nil
	})
	return busy
}

var errStopQuery = errors.New("stop")

// autoTests runs the restore tests that are due, one after another.
func (s *Service) autoTests(ctx context.Context, cfg *v1.Config) {
	now := time.Now()
	verified := map[string]bool{}
	for _, p := range cfg.Plans {
		if ctx.Err() != nil {
			return
		}
		if p.GetSchedule().GetDisabled() || s.planRun(cfg, p.Id).snapshot == nil {
			continue
		}
		appID, _ := HookApp(p)
		if appID == "" && !s.coversDiscoveredApp(ctx, p.Id) {
			continue
		}
		if s.nextFileTest(p.Id, now).due(now) && !s.repoBusy(cfg, p.Repo, time.Now()) {
			if _, err := s.RestoreTest(ctx, p.Id, "schedule", "system"); err != nil {
				zap.S().Warnw("scheduled restore test", "plan", p.Id, "error", err)
			}
		}
		if appID != "" && !strings.HasPrefix(appID, dbdump.SetKeyPrefix) && s.docker != nil {
			verified[appID] = true
			s.autoDatabaseTest(ctx, cfg, appID)
		}
	}
	// relyper #94: apps whose databases only a database plan dumps.
	if s.docker != nil && len(dbSetPlans(cfg)) > 0 {
		for _, a := range s.Inventory(ctx, false).Apps {
			if ctx.Err() != nil {
				return
			}
			if verified[a.ID] || a.Kind == discovery.KindGroup {
				continue
			}
			s.autoDatabaseTest(ctx, cfg, a.ID)
		}
	}
}

func (s *Service) autoDatabaseTest(ctx context.Context, cfg *v1.Config, appID string) {
	src, _ := s.verifySources(ctx, cfg, appID)
	if len(src) == 0 {
		return
	}
	now := time.Now()
	if !s.nextDatabaseTest(appID, src, now).due(now) {
		return
	}
	for _, x := range src {
		if s.repoBusy(cfg, x.plan.Repo, now) {
			return // the next round tries again
		}
	}
	if _, err := s.VerifyApp(ctx, appID, "schedule", "system"); err != nil {
		zap.S().Warnw("scheduled database verification", "app", appID, "error", err)
	}
}
