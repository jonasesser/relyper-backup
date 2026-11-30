// Relyper-owned file (not part of upstream Backrest).

package api

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/cryptoutil"
	"google.golang.org/protobuf/types/known/emptypb"
)

// A backup whose forget failed counts as "with warnings" on the dashboard;
// a clean flow stays a success.
func TestRelyperSummaryFlowIssues(t *testing.T) {
	t.Parallel()

	repoGUID := cryptoutil.MustRandomID(cryptoutil.DefaultIDBits)
	sut := createSystemUnderTest(t, createConfigManager(&v1.Config{
		Version:  4,
		Modno:    1234,
		Instance: "test",
		Repos: []*v1.Repo{
			{Id: "local", Guid: repoGUID, Uri: t.TempDir(), Password: "test", Flags: []string{"--no-cache"}},
		},
		Plans: []*v1.Plan{{Id: "test", Repo: "local", Paths: []string{t.TempDir()}}},
	}))

	start := time.Now().Add(-2 * time.Hour).UnixMilli()
	add := func(flow int64, at int64, status v1.OperationStatus, op any) {
		o := &v1.Operation{
			InstanceId: "test", RepoId: "local", RepoGuid: repoGUID, PlanId: "test",
			FlowId: flow, Status: status, UnixTimeStartMs: at, UnixTimeEndMs: at + 1000,
		}
		switch x := op.(type) {
		case *v1.Operation_OperationBackup:
			o.Op = x
		case *v1.Operation_OperationForget:
			o.Op = x
		}
		if err := sut.oplog.Add(o); err != nil {
			t.Fatal(err)
		}
	}
	backup := &v1.Operation_OperationBackup{OperationBackup: &v1.OperationBackup{}}
	forget := &v1.Operation_OperationForget{OperationForget: &v1.OperationForget{}}

	// Older flow: forget failed. Newer flow: everything fine.
	add(1, start, v1.OperationStatus_STATUS_SUCCESS, backup)
	add(1, start+60_000, v1.OperationStatus_STATUS_ERROR, forget)
	add(2, start+3_600_000, v1.OperationStatus_STATUS_SUCCESS, backup)
	add(2, start+3_660_000, v1.OperationStatus_STATUS_SUCCESS, forget)

	resp, err := sut.handler.GetSummaryDashboard(context.Background(), connect.NewRequest(&emptypb.Empty{}))
	if err != nil {
		t.Fatal(err)
	}
	s := resp.Msg.PlanSummaries[0]
	got := s.RecentBackups.Status
	want := []v1.OperationStatus{v1.OperationStatus_STATUS_SUCCESS, v1.OperationStatus_STATUS_WARNING}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("recent backup statuses = %v, want %v", got, want)
	}
	if s.BackupsWarningLast_30Days != 1 || s.BackupsSuccessLast_30Days != 1 {
		t.Errorf("warning/success counts = %d/%d, want 1/1", s.BackupsWarningLast_30Days, s.BackupsSuccessLast_30Days)
	}
	if s.ProtectedBytes != 0 {
		t.Errorf("protected bytes = %d", s.ProtectedBytes)
	}
}
