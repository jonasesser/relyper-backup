package infra

import (
	"context"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/config"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/oplog/sqlitestore"
)

// relyper #102: failures fixed by a later run do not count.
func TestOverviewResolvedFailures(t *testing.T) {
	st, err := sqlitestore.NewMemorySqliteStore(t)
	if err != nil {
		t.Fatal(err)
	}
	ol, err := oplog.NewOpLog(st)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &v1.Config{Instance: "i", Repos: []*v1.Repo{{Id: "r", Uri: "/x", Guid: "g"}},
		Plans: []*v1.Plan{{Id: "a", Repo: "r"}, {Id: "b", Repo: "r"}}}
	now := time.Now()
	add := func(plan string, min int, status v1.OperationStatus, forget bool) {
		op := &v1.Operation{InstanceId: "i", RepoId: "r", RepoGuid: "g", PlanId: plan, Status: status,
			UnixTimeStartMs: now.Add(time.Duration(min) * time.Minute).UnixMilli(), DisplayMessage: "locked"}
		op.UnixTimeEndMs = op.UnixTimeStartMs + 1000
		if forget {
			op.Op = &v1.Operation_OperationForget{OperationForget: &v1.OperationForget{}}
		} else {
			op.Op = &v1.Operation_OperationCheck{OperationCheck: &v1.OperationCheck{}}
		}
		if err := ol.Add(op); err != nil {
			t.Fatal(err)
		}
	}
	add("a", -60, v1.OperationStatus_STATUS_ERROR, true)
	add("a", -50, v1.OperationStatus_STATUS_ERROR, true)
	add("a", -10, v1.OperationStatus_STATUS_SUCCESS, true) // fixes both
	add("b", -40, v1.OperationStatus_STATUS_SUCCESS, true)
	add("b", -30, v1.OperationStatus_STATUS_ERROR, true) // still open
	add("_system_", -20, v1.OperationStatus_STATUS_ERROR, false)
	add("_system_", -5, v1.OperationStatus_STATUS_SUCCESS, false) // check passed later
	s := &Service{d: Deps{Config: &config.MemoryStore{Config: cfg}, OpLog: ol}}
	o, err := s.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if o.FailedCount24h != 1 || len(o.Failed24h) != 1 || o.Failed24h[0].Plan != "b" || o.ResolvedCount24h != 3 {
		t.Fatalf("failed %d %+v, resolved %d", o.FailedCount24h, o.Failed24h, o.ResolvedCount24h)
	}
}
