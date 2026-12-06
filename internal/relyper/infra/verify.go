package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"go.uber.org/zap"
)

// VerifyRecord is a database verification from a snapshot.
type VerifyRecord struct {
	App          string                `json:"app"`
	Plan         string                `json:"plan"`
	Repo         string                `json:"repo"`
	SnapshotID   string                `json:"snapshot_id"`
	SnapshotTime string                `json:"snapshot_time"`
	Time         string                `json:"time"`
	OK           bool                  `json:"ok"`
	Error        string                `json:"error,omitempty"`
	Results      []dbdump.VerifyResult `json:"results,omitempty"`
	Trigger      string                `json:"trigger"` // manual, schedule
	Steps        []TestStep            `json:"steps,omitempty"`
	// Warnings are problems the test got past, e.g. a read from the
	// storage that only worked on a later try (relyper #99).
	Warnings []string `json:"warnings,omitempty"`
	// Snapshots are all snapshots the test used (app plan and database
	// plans); Plan and SnapshotID name the first.
	Snapshots []VerifySnapshot `json:"snapshots,omitempty"`
}

// RestoreTestRecord is a file restore test from a snapshot.
type RestoreTestRecord struct {
	Plan         string         `json:"plan"`
	Repo         string         `json:"repo"`
	SnapshotID   string         `json:"snapshot_id"`
	SnapshotTime string         `json:"snapshot_time"`
	Time         string         `json:"time"`
	OK           bool           `json:"ok"`
	Error        string         `json:"error,omitempty"`
	Files        []RestoredFile `json:"files,omitempty"`
	Trigger      string         `json:"trigger"`
	Steps        []TestStep     `json:"steps,omitempty"`
	Warnings     []string       `json:"warnings,omitempty"` // relyper #99
}

// RestoredFile is one sample file of a restore test.
type RestoredFile struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (s *Service) tmpDir(prefix string) (string, error) {
	base := filepath.Join(s.d.DataDir, "tmp")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, prefix)
}

func (s *Service) plan(cfg *v1.Config, id string) *v1.Plan {
	for _, p := range cfg.Plans {
		if p.Id == id {
			return p
		}
	}
	return nil
}

// VerifyApp restores the database dumps of the app from the latest snapshot
// of its app plan into throwaway containers and checks their content.
func (s *Service) VerifyApp(ctx context.Context, appID, trigger, actor string) (*VerifyRecord, error) {
	lg, err := s.beginTest(TestDatabase, appID, trigger)
	if err != nil {
		return nil, err
	}
	return s.verifyApp(ctx, lg, appID, trigger, actor)
}

// StartVerifyApp starts a database restore test in the background. It
// fails at once if one is already running for the app; everything else
// shows up in the live test (LiveTest) and the stored results.
func (s *Service) StartVerifyApp(appID, trigger, actor string) error {
	lg, err := s.beginTest(TestDatabase, appID, trigger)
	if err != nil {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		defer cancel()
		if _, err := s.verifyApp(ctx, lg, appID, trigger, actor); err != nil {
			zap.S().Warnw("database verification", "app", appID, "error", err)
		}
	}()
	return nil
}

// verifySource is a snapshot with database dumps of an app: the newest
// snapshot of its app plan, or of a database plan that dumps some of its
// database servers (labels are those servers' names in the manifest).
type verifySource struct {
	plan   *v1.Plan
	run    planRun
	dir    string          // dump directory in the snapshot
	labels map[string]bool // nil: every dump in the manifest
}

// verifySources finds the snapshots with database dumps of an app.
// noSnapshot lists plans that dump the app but have no snapshot yet.
func (s *Service) verifySources(ctx context.Context, cfg *v1.Config, appID string) (out []verifySource, noSnapshot []string) {
	var app verifySource
	for _, p := range cfg.Plans {
		id, dir := HookApp(p)
		if id != appID {
			continue
		}
		r := s.planRun(cfg, p.Id)
		if r.snapshot == nil {
			noSnapshot = append(noSnapshot, p.Id)
			continue
		}
		if app.run.snapshot == nil || r.snapshot.UnixTimeMs > app.run.snapshot.UnixTimeMs {
			app = verifySource{plan: p, run: r, dir: dbdump.Dir(dir, appID)}
		}
	}
	if app.plan != nil {
		out = append(out, app)
		noSnapshot = nil
	}
	// relyper #94: database plans (e.g. a shared "db-others") dump the
	// servers of many apps; test the dumps of this app's servers.
	inv := s.Inventory(ctx, false)
	a := inv.Find(appID)
	if a == nil {
		return out, noSnapshot
	}
	for _, p := range dbSetPlans(cfg) {
		labels := map[string]bool{}
		for _, svc := range a.Services {
			if svc.Database == nil && len(dbdump.ServiceSQLite(svc)) == 0 {
				continue
			}
			srvApp, srvName := serverOf(inv, *a, svc)
			if len(p.selects(srvApp, srvName)) == 0 {
				continue
			}
			label := a.Name + "." + svc.Name
			if svc.Member != "" {
				label = svc.Name // group services are named "<member>.<service>"
			}
			labels[label] = true
		}
		if len(labels) == 0 {
			continue
		}
		r := s.planRun(cfg, p.plan.Id)
		if r.snapshot == nil {
			noSnapshot = append(noSnapshot, p.plan.Id)
			continue
		}
		out = append(out, verifySource{plan: p.plan, run: r, dir: dbdump.Dir(p.dir, p.key), labels: labels})
	}
	return out, noSnapshot
}

// VerifySnapshot is one snapshot a database restore test used.
type VerifySnapshot struct {
	Plan         string `json:"plan"`
	Repo         string `json:"repo"`
	SnapshotID   string `json:"snapshot_id"`
	SnapshotTime string `json:"snapshot_time"`
}

func (s *Service) verifyApp(ctx context.Context, lg *testLog, appID, trigger, actor string) (rec *VerifyRecord, err error) {
	defer func() {
		if rec == nil {
			lg.end(false, err)
		}
	}()
	lg.Stage("Finding the newest snapshots with the database dumps of " + appID)
	if s.docker == nil {
		return nil, errors.New("docker is not available")
	}
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	sources, waiting := s.verifySources(ctx, cfg, appID)
	if len(sources) == 0 {
		if len(waiting) > 0 {
			return nil, fmt.Errorf("plan %s dumps the databases of %s but has no snapshot yet: run a backup of it first", strings.Join(waiting, ", "), appID)
		}
		return nil, fmt.Errorf("no plan dumps the databases of %s: create a backup plan for it (Back up app and databases) or add it to a database plan", appID)
	}
	rec = &VerifyRecord{App: appID, Time: fmtTime(time.Now()), Trigger: trigger}
	var found []string
	for _, src := range sources {
		vs := VerifySnapshot{Plan: src.plan.Id, Repo: src.plan.Repo, SnapshotID: src.run.snapshot.Id, SnapshotTime: fmtTime(time.UnixMilli(src.run.snapshot.UnixTimeMs))}
		rec.Snapshots = append(rec.Snapshots, vs)
		found = append(found, fmt.Sprintf("plan %s: snapshot %s from %s (repository %s)", vs.Plan, short(vs.SnapshotID), vs.SnapshotTime, vs.Repo))
	}
	first := rec.Snapshots[0]
	rec.Plan, rec.Repo, rec.SnapshotID, rec.SnapshotTime = first.Plan, first.Repo, first.SnapshotID, first.SnapshotTime
	lg.Done(strings.Join(found, "; "))
	finish := func(err error) (*VerifyRecord, error) {
		rec.Steps = lg.end(rec.OK && err == nil, err)
		if err != nil {
			rec.OK, rec.Error = false, err.Error()
		}
		if serr := s.store.addVerification(*rec); serr != nil {
			return rec, serr
		}
		outcome := "ok"
		if !rec.OK {
			outcome = "failed"
			s.notify(fmt.Sprintf("Relyper Backup: database restore test of %s FAILED", appID), verifySummary(rec))
		}
		s.record(actor, "verify.databases", outcome, fmt.Sprintf("%s snapshot %s: %s", appID, short(rec.SnapshotID), verifySummary(rec)))
		return rec, nil
	}
	lg.Stage("Creating a temporary folder for the downloaded dumps")
	tmp, err := s.tmpDir("verify-")
	if err != nil {
		return finish(err)
	}
	defer os.RemoveAll(tmp)
	rec.OK = true
	tested := 0
	for _, src := range sources {
		n, err := s.verifySource(ctx, lg, rec, src, tmp)
		if err != nil {
			rec.OK = false
			if len(sources) == 1 {
				os.RemoveAll(tmp)
				return finish(err)
			}
			lg.Problem(firstLine(err.Error()))
			if rec.Error != "" {
				rec.Error += "; "
			}
			rec.Error += "plan " + src.plan.Id + ": " + firstLine(err.Error())
		}
		tested += n
	}
	if tested == 0 && rec.Error == "" {
		rec.OK = false
		rec.Error = "the snapshots contain no database dump of this app"
	}
	lg.Stage("Deleting the temporary folder")
	if err := os.RemoveAll(tmp); err != nil {
		lg.Problem(firstLine(err.Error()))
	}
	return finish(nil)
}

// verifySource tests the dumps of one snapshot; it returns how many it
// tested. An error means the snapshot could not be read at all.
func (s *Service) verifySource(ctx context.Context, lg *testLog, rec *VerifyRecord, src verifySource, tmp string) (int, error) {
	repo, err := s.d.Orchestrator.GetRepoOrchestrator(src.plan.Repo)
	if err != nil {
		return 0, err
	}
	lg.Stagef("Reading the list of database dumps (manifest) from the snapshot of plan %s", src.plan.Id)
	var mb bytes.Buffer
	if err := repo.Dump(ctx, src.run.snapshot.Id, path.Join(src.dir, dbdump.ManifestName), &mb); err != nil {
		return 0, fmt.Errorf("reading the dump manifest from the snapshot: %w", err)
	}
	var m dbdump.Manifest
	if err := json.Unmarshal(mb.Bytes(), &m); err != nil {
		return 0, fmt.Errorf("the dump manifest in the snapshot is unreadable: %w", err)
	}
	var dumps []dbdump.Dump
	for _, d := range m.Dumps {
		if src.labels == nil || src.labels[d.Service] {
			dumps = append(dumps, d)
		}
	}
	var stopped []string
	for _, l := range m.Stopped {
		if src.labels == nil || src.labels[l] {
			stopped = append(stopped, l)
		}
	}
	if len(dumps) == 0 {
		if len(stopped) > 0 {
			lg.Done("no dump: " + strings.Join(stopped, ", ") + " was stopped at backup time; its files are backed up as files")
			return 0, nil
		}
		return 0, errors.New("the snapshot contains no dump of this app's databases")
	}
	detail := fmt.Sprintf("%d %s of this app: %s", len(dumps), plural(len(dumps), "dump", "dumps"), dumpNames(dumps))
	if other := len(m.Dumps) - len(dumps); other > 0 {
		detail += fmt.Sprintf("; %d %s of other apps in this plan %s tested with those apps", other, plural(other, "dump", "dumps"), plural(other, "is", "are"))
	}
	lg.Done(detail)
	for _, d := range dumps {
		name := dumpName(d)
		local := filepath.Join(tmp, filepath.Base(d.File))
		lg.Stagef("%s: downloading the dump %s (%s) from the snapshot", name, d.File, formatBytes(d.Bytes))
		// relyper #96, #98: FTP storage at times answers a read with "does
		// not exist" for a pack that is there (seen with dumps of 50 MB and
		// more; the same download worked minutes later). Try up to three
		// times with a pause before calling the dump unreadable.
		var err, lastErr error
		failedTries := 0
		// How each try reads the dump. relyper #115/#116: some FTP servers
		// fail reads of a part of a file but serve whole files, so rclone
		// repositories load the needed packs whole (FTP: on the first try).
		modes := []string{"normal", "one", "one"}
		if repo.PrefersWholePacks() {
			modes = []string{"whole", "normal", "one"}
		} else if repo.SupportsWholePacks() {
			modes = []string{"normal", "whole", "one"}
		}
		for attempt := 1; attempt <= downloadAttempts; attempt++ {
			mode := modes[min(attempt, len(modes))-1]
			if attempt == 1 && mode == "whole" {
				lg.Progress("loading the pack files the dump needs as whole files, then reading the dump locally")
			}
			var f *os.File
			f, err = os.OpenFile(local, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return 0, err
			}
			dctx, cancel := context.WithTimeout(ctx, downloadTimeout)
			switch mode {
			case "whole":
				work := filepath.Join(tmp, "whole-packs")
				err = repo.DumpWholePacks(dctx, src.run.snapshot.Id, path.Join(src.dir, d.File), work, f, lg.Progress)
				_ = os.RemoveAll(work)
			case "one":
				// relyper #103: read one piece at a time; some FTP servers
				// refuse parallel reads of the same pack.
				err = repo.DumpOneAtATime(dctx, src.run.snapshot.Id, path.Join(src.dir, d.File), f)
			default:
				err = repo.Dump(dctx, src.run.snapshot.Id, path.Join(src.dir, d.File), f)
			}
			timedOut := dctx.Err() == context.DeadlineExceeded
			cancel()
			f.Close()
			if err != nil && timedOut {
				err = fmt.Errorf("no result after %s; the storage is too slow or the connection hangs", downloadTimeout)
			}
			if err == nil || ctx.Err() != nil || attempt == downloadAttempts {
				break
			}
			failedTries, lastErr = failedTries+1, err
			lg.Problem(resticError(err))
			select {
			case <-ctx.Done():
			case <-time.After(downloadPause):
			}
			switch modes[min(attempt+1, len(modes))-1] {
			case "whole":
				lg.Stagef("%s: downloading the pack files of the dump as whole files, then reading the dump locally (try %d of %d)", name, attempt+1, downloadAttempts)
			case "one":
				lg.Stagef("%s: downloading the dump again, one piece at a time (try %d of %d)", name, attempt+1, downloadAttempts)
			default:
				lg.Stagef("%s: downloading the dump again (try %d of %d)", name, attempt+1, downloadAttempts)
			}
		}
		if err == nil && failedTries > 0 {
			rec.Warnings = append(rec.Warnings, fmt.Sprintf("%s: reading the dump from the storage failed %d %s and worked on try %d; the storage answers unreliably (%s)", name, failedTries, plural(failedTries, "time", "times"), failedTries+1, clip(firstLine(resticError(lastErr)), 240)))
		}
		if err != nil {
			msg := "reading the dump from the snapshot failed: " + resticError(err)
			lg.Problem(resticError(err))
			rec.OK = false
			rec.Results = append(rec.Results, dbdump.VerifyResult{Service: d.Service, Database: d.Database, Engine: d.Engine, Image: d.Image, Problems: []string{msg}})
			continue
		}
		vctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
		r, err := dbdump.Verify(vctx, s.docker, d, local, prefixed{lg, name + ": "})
		cancel()
		_ = os.Remove(local)
		if err != nil {
			lg.Problem(firstLine(err.Error()))
			rec.OK = false
			rec.Results = append(rec.Results, dbdump.VerifyResult{Service: d.Service, Database: d.Database, Engine: d.Engine, Image: d.Image, Problems: []string{firstLine(err.Error())}})
			continue
		}
		rec.Results = append(rec.Results, *r)
		if r.OK {
			lg.Result(true, name+": restore test passed", statsSummary(d.Engine, r.Expected))
		} else {
			rec.OK = false
			lg.Result(false, name+": restore test failed", strings.Join(r.Problems, "; "))
		}
	}
	return len(dumps), nil
}

func dumpName(d dbdump.Dump) string {
	if d.Database != "" && d.Database != d.Service {
		return d.Service + "/" + d.Database
	}
	return d.Service
}

func dumpNames(ds []dbdump.Dump) string {
	names := make([]string, 0, len(ds))
	for _, d := range ds {
		names = append(names, dumpName(d)+" ("+d.Engine+")")
	}
	return strings.Join(names, ", ")
}

// statsUnit is what the dump-time counts of an engine count per database.
func statsUnit(engine string) (one, many string) {
	switch engine {
	case discovery.EngineMongo:
		return "collection", "collections"
	case discovery.EngineRedis:
		return "key", "keys"
	}
	return "table", "tables"
}

// statsSummary describes the counts recorded at dump time, e.g.
// "shop: 12 tables, crm: 3 tables".
func statsSummary(engine string, st map[string]int64) string {
	if len(st) == 0 {
		return "restored and readable"
	}
	one, many := statsUnit(engine)
	names := make([]string, 0, len(st))
	for n := range st {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, 6)
	for i, n := range names {
		if i == 5 {
			parts = append(parts, fmt.Sprintf("and %d more", len(names)-5))
			break
		}
		parts = append(parts, fmt.Sprintf("%s: %d %s", n, st[n], plural(int(st[n]), one, many)))
	}
	var total int64
	for _, n := range st {
		total += n
	}
	if total == 0 {
		// relyper #95: an empty database restores trivially; say so.
		return strings.Join(parts, ", ") + " – same as at backup time, but the database was already empty (no " + many + ") when it was backed up"
	}
	return strings.Join(parts, ", ") + " – same as at backup time"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func verifySummary(r *VerifyRecord) string {
	if r.Error != "" {
		return r.Error
	}
	ok := 0
	var problems []string
	for _, x := range r.Results {
		if x.OK {
			ok++
		} else {
			for _, p := range x.Problems {
				problems = append(problems, x.Service+": "+p)
			}
		}
	}
	msg := fmt.Sprintf("%d of %d databases restored and checked", ok, len(r.Results))
	if len(problems) > 0 {
		msg += "; " + fmt.Sprint(problems)
	}
	if len(r.Warnings) > 0 {
		msg += "; warning: " + strings.Join(r.Warnings, "; ")
	}
	return msg
}

// clip shortens s to at most n bytes, keeping its end (where restic puts
// the reason).
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// Downloading one dump from the repository: time limit per try, number of
// tries and the pause between them.
const (
	downloadTimeout  = 45 * time.Minute
	downloadAttempts = 3
)

var downloadPause = 30 * time.Second

const (
	sampleFiles    = 5
	sampleMaxBytes = 256 << 20
	listBudget     = 40 // directory listings per test
)

// RestoreTest restores a few sample files of the latest snapshot of a plan
// into a temporary directory and checks their sizes. It proves that the
// repository, its password and the data are usable for a restore.
func (s *Service) RestoreTest(ctx context.Context, planID, trigger, actor string) (*RestoreTestRecord, error) {
	lg, err := s.beginTest(TestFiles, planID, trigger)
	if err != nil {
		return nil, err
	}
	return s.restoreTest(ctx, lg, planID, trigger, actor)
}

// StartRestoreTest starts a file restore test in the background; see
// StartVerifyApp.
func (s *Service) StartRestoreTest(planID, trigger, actor string) error {
	lg, err := s.beginTest(TestFiles, planID, trigger)
	if err != nil {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		defer cancel()
		if _, err := s.restoreTest(ctx, lg, planID, trigger, actor); err != nil {
			zap.S().Warnw("restore test", "plan", planID, "error", err)
		}
	}()
	return nil
}

func (s *Service) restoreTest(ctx context.Context, lg *testLog, planID, trigger, actor string) (rec *RestoreTestRecord, err error) {
	defer func() {
		if rec == nil {
			lg.end(false, err)
		}
	}()
	lg.Stage("Finding the newest snapshot of plan " + planID)
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	plan := s.plan(cfg, planID)
	if plan == nil {
		return nil, fmt.Errorf("plan %q not found", planID)
	}
	run := s.planRun(cfg, planID)
	if run.snapshot == nil {
		return nil, fmt.Errorf("plan %q has no snapshot yet: run a backup first", planID)
	}
	rec = &RestoreTestRecord{Plan: planID, Repo: plan.Repo, SnapshotID: run.snapshot.Id, SnapshotTime: fmtTime(time.UnixMilli(run.snapshot.UnixTimeMs)), Time: fmtTime(time.Now()), Trigger: trigger}
	lg.Done(fmt.Sprintf("snapshot %s from %s, repository %s", short(rec.SnapshotID), rec.SnapshotTime, plan.Repo))
	finish := func(err error) (*RestoreTestRecord, error) {
		rec.Steps = lg.end(rec.OK && err == nil, err)
		if err != nil {
			rec.OK, rec.Error = false, err.Error()
		}
		if serr := s.store.addRestoreTest(*rec); serr != nil {
			return rec, serr
		}
		outcome := "ok"
		if !rec.OK {
			outcome = "failed"
			s.notify(fmt.Sprintf("Relyper Backup: restore test of plan %s FAILED", planID), restoreSummary(rec))
		}
		s.record(actor, "restore_test", outcome, fmt.Sprintf("plan %s snapshot %s: %s", planID, short(rec.SnapshotID), restoreSummary(rec)))
		return rec, nil
	}
	repo, err := s.d.Orchestrator.GetRepoOrchestrator(plan.Repo)
	if err != nil {
		return finish(err)
	}
	// Pick sample files: walk the snapshot breadth-first, take files from
	// different directories.
	lg.Stagef("Choosing up to %d sample files from different folders of the snapshot", sampleFiles)
	type cand struct {
		path string
		size int64
	}
	var picked []cand
	var total int64
	queue := append([]string(nil), run.snapshot.Paths...)
	sort.Strings(queue)
	listings := 0
	for len(queue) > 0 && len(picked) < sampleFiles && listings < listBudget {
		dir := queue[0]
		queue = queue[1:]
		listings++
		entries, err := repo.ListSnapshotFiles(ctx, run.snapshot.Id, dir)
		if err != nil {
			return finish(fmt.Errorf("listing %s in the snapshot: %w", dir, err))
		}
		took := false
		for _, e := range entries {
			if e.Path == dir {
				continue
			}
			switch e.Type {
			case "dir":
				queue = append(queue, e.Path)
			case "file":
				if !took && e.Size > 0 && total+e.Size <= sampleMaxBytes && len(picked) < sampleFiles {
					picked = append(picked, cand{e.Path, e.Size})
					total += e.Size
					took = true
				}
			}
		}
	}
	if len(picked) == 0 {
		return finish(errors.New("the snapshot contains no regular file to test with"))
	}
	lg.Done(fmt.Sprintf("%d %s, %s in total (looked into %d %s)", len(picked), plural(len(picked), "file", "files"), formatBytes(total), listings, plural(listings, "folder", "folders")))
	lg.Stage("Creating a temporary folder for the restored files")
	tmp, err := s.tmpDir("restoretest-")
	if err != nil {
		return finish(err)
	}
	lg.Done(tmp)
	rec.OK = true
	for i, c := range picked {
		target := filepath.Join(tmp, fmt.Sprint(i))
		rf := RestoredFile{Path: c.path, Size: c.size}
		lg.Stagef("Restoring %s (%s) and checking its size", c.path, formatBytes(c.size))
		if _, err := repo.Restore(ctx, run.snapshot.Id, c.path, target, nil); err != nil {
			rf.Error = resticError(err)
		} else if fi, err := os.Stat(filepath.Join(target, path.Base(c.path))); err != nil {
			rf.Error = "restored file not found"
		} else if fi.Size() != c.size {
			rf.Error = fmt.Sprintf("restored size %d, expected %d", fi.Size(), c.size)
		} else {
			rf.OK = true
		}
		if rf.OK {
			lg.Done("restored, size matches")
		} else {
			rec.OK = false
			lg.Problem(rf.Error)
		}
		rec.Files = append(rec.Files, rf)
	}
	lg.Stage("Deleting the temporary folder")
	if err := os.RemoveAll(tmp); err != nil {
		lg.Problem(firstLine(err.Error()))
	}
	return finish(nil)
}

func restoreSummary(r *RestoreTestRecord) string {
	if r.Error != "" {
		return r.Error
	}
	ok := 0
	for _, f := range r.Files {
		if f.OK {
			ok++
		}
	}
	return fmt.Sprintf("%d of %d sample files restored with the expected size", ok, len(r.Files))
}

// Verifications returns the stored database verifications of an app, newest
// first.
func (s *Service) Verifications(appID string) []VerifyRecord { return s.store.verifications(appID) }

// RestoreTests returns the stored restore tests of a plan, newest first.
func (s *Service) RestoreTests(planID string) []RestoreTestRecord {
	return s.store.restoreTests(planID)
}
