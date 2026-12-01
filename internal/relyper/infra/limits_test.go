package infra

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/config"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/oplog/sqlitestore"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/quota"
)

func TestLimitState(t *testing.T) {
	l := &RepoLimit{Bytes: 100}
	for used, want := range map[int64]string{0: LimitOK, 79: LimitOK, 80: LimitWarning, 99: LimitWarning, 100: LimitReached, 150: LimitReached} {
		if got := limitState(used, l); got != want {
			t.Errorf("used %d: %q, want %q", used, got, want)
		}
	}
	if limitState(500, nil) != "" {
		t.Error("no limit must give no state")
	}
}

func TestUsedStorage(t *testing.T) {
	snap := func(ms, added int64, forgot bool) *v1.Operation {
		return &v1.Operation{Op: &v1.Operation_OperationIndexSnapshot{OperationIndexSnapshot: &v1.OperationIndexSnapshot{
			Forgot: forgot, Snapshot: &v1.ResticSnapshot{UnixTimeMs: ms, Summary: &v1.SnapshotSummary{DataAdded: added}}}}}
	}
	stats := func(ms, size int64) *v1.Operation {
		return &v1.Operation{UnixTimeStartMs: ms, Op: &v1.Operation_OperationStats{OperationStats: &v1.OperationStats{Stats: &v1.RepoStats{TotalSize: size}}}}
	}
	var u usedStorage
	for _, op := range []*v1.Operation{snap(1000, 50, false), snap(500, 40, true)} {
		u.add(op)
	}
	if used, est := u.result(); used != 50 || !est {
		t.Fatalf("without stats: %d %v", used, est)
	}
	for _, op := range []*v1.Operation{stats(2000, 30), snap(3000, 7, false), stats(1500, 999)} {
		u.add(op)
	}
	// Latest stats (30) plus the snapshot made after it (7).
	if used, est := u.result(); used != 37 || !est {
		t.Fatalf("with stats: %d %v", used, est)
	}
}

func TestRepoLimitAndGate(t *testing.T) {
	st, err := sqlitestore.NewMemorySqliteStore(t)
	if err != nil {
		t.Fatal(err)
	}
	ol, err := oplog.NewOpLog(st)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &v1.Config{Instance: "i", Repos: []*v1.Repo{{Id: "r", Uri: "/repo", Guid: "g"}, {Id: "other", Uri: "/o", Guid: "g2"}}}
	add := func(ms, size int64) {
		if err := ol.Add(&v1.Operation{InstanceId: "i", RepoId: "r", RepoGuid: "g", PlanId: "_system_", UnixTimeStartMs: ms, Status: v1.OperationStatus_STATUS_SUCCESS,
			Op: &v1.Operation_OperationStats{OperationStats: &v1.OperationStats{Stats: &v1.RepoStats{TotalSize: size}}}}); err != nil {
			t.Fatal(err)
		}
	}
	add(1000, 900)
	root := t.TempDir()
	s := &Service{d: Deps{Config: &config.MemoryStore{Config: cfg}, OpLog: ol}, s: Settings{TagsPath: filepath.Join(root, "relyper-tags.json")},
		notified: map[string]string{}}
	s.inv, s.invAt = &discovery.Inventory{}, time.Now()

	if _, err := s.SetRepoLimit("missing", 10, true, "t"); err == nil {
		t.Fatal("unknown repository accepted")
	}
	if _, err := s.SetRepoLimit("r", -1, true, "t"); err == nil {
		t.Fatal("negative limit accepted")
	}
	if err := s.BackupAllowed("r"); err != nil {
		t.Fatalf("no limit: %v", err)
	}
	// Warn only: backups go on.
	if _, err := s.SetRepoLimit("r", 1000, false, "t"); err != nil {
		t.Fatal(err)
	}
	if err := s.BackupAllowed("r"); err != nil {
		t.Fatalf("warn-only limit blocked: %v", err)
	}
	u, err := s.Usage(context.Background())
	if err != nil || u[0].Used != 900 || u[0].Limit == nil || u[0].LimitState != LimitWarning || u[1].Limit != nil {
		t.Fatalf("usage %+v %v", u, err)
	}
	// Blocking limit below the use.
	if _, err := s.SetRepoLimit("r", 800, true, "t"); err != nil {
		t.Fatal(err)
	}
	quota.SetGate(s.BackupAllowed)
	defer quota.SetGate(nil)
	if err := quota.Check("r"); err == nil || !strings.Contains(err.Error(), "storage limit") {
		t.Fatalf("reached limit did not block: %v", err)
	}
	if err := quota.Check("other"); err != nil {
		t.Fatalf("other repository blocked: %v", err)
	}
	o, err := s.Overview(context.Background())
	if err != nil || !strings.Contains(strings.Join(o.Attention, ";"), "storage limit of r reached") {
		t.Fatalf("overview attention %v %v", o, err)
	}
	// After prune and a new stats run the use is below the limit again.
	add(2000, 500)
	if err := quota.Check("r"); err != nil {
		t.Fatalf("still blocked after freeing space: %v", err)
	}
	// Removing the limit.
	if l, err := s.SetRepoLimit("r", 0, false, "t"); err != nil || l != nil {
		t.Fatalf("remove: %v %v", l, err)
	}
	if lim, _ := s.loadLimits(); len(lim) != 0 {
		t.Fatalf("limit not removed: %v", lim)
	}
}
