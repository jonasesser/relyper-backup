package infra

import (
	"context"
	"strings"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/config"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/oplog/sqlitestore"
)

// A failed prune is explained, with the next attempt.
func TestOverviewExplainsFailedPrune(t *testing.T) {
	st, err := sqlitestore.NewMemorySqliteStore(t)
	if err != nil {
		t.Fatal(err)
	}
	ol, err := oplog.NewOpLog(st)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	add := func(op *v1.Operation, at time.Time, status v1.OperationStatus) *v1.Operation {
		op.InstanceId, op.RepoId, op.RepoGuid, op.PlanId, op.Status = "i", "r", "g", "_system_", status
		op.UnixTimeStartMs = at.UnixMilli()
		if err := ol.Add(op); err != nil {
			t.Fatal(err)
		}
		return op
	}
	prune := func() *v1.Operation {
		return &v1.Operation{Op: &v1.Operation_OperationPrune{OperationPrune: &v1.OperationPrune{}}}
	}
	failed := add(prune(), now.Add(-time.Hour), v1.OperationStatus_STATUS_ERROR)
	next := now.Add(5 * time.Hour)
	add(prune(), next, v1.OperationStatus_STATUS_PENDING)
	s := &Service{d: Deps{OpLog: ol, Config: &config.MemoryStore{Config: &v1.Config{Instance: "i", Repos: []*v1.Repo{{Id: "r", Uri: "/x", Guid: "g"}}}}}}
	get := func() OpSummary {
		o, err := s.Overview(context.Background())
		if err != nil || len(o.Failed24h) != 1 {
			t.Fatalf("%+v %v", o, err)
		}
		return o.Failed24h[0]
	}
	if f := get(); f.Hint != PruneFailedHint || f.Next != fmtTime(next) {
		t.Fatalf("%+v", f)
	}
	add(&v1.Operation{Op: &v1.Operation_OperationCheck{OperationCheck: &v1.OperationCheck{}}}, now.Add(-time.Minute), v1.OperationStatus_STATUS_SUCCESS)
	if f := get(); !strings.Contains(f.Hint, "check since then found no errors") {
		t.Fatalf("%+v", f)
	}
	if _, body := operationMessage(failed, false); !strings.Contains(body, "Backups keep running") {
		t.Fatal(body)
	}
}
