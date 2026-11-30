// Relyper-owned file (not part of upstream Backrest).

package lockrepair

import (
	"errors"
	"slices"
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/orchestrator/tasks"
)

type fakeSched struct {
	cfg       *v1.Config
	scheduled []tasks.Task
	callbacks []func(error)
}

func (f *fakeSched) Config() *v1.Config { return f.cfg }
func (f *fakeSched) GetRepo(id string) (*v1.Repo, error) {
	for _, r := range f.cfg.Repos {
		if r.Id == id {
			return r, nil
		}
	}
	return nil, errors.New("no repo")
}
func (f *fakeSched) ScheduleTask(t tasks.Task, _ int, cbs ...func(error)) (int64, error) {
	f.scheduled = append(f.scheduled, t)
	f.callbacks = append(f.callbacks, cbs...)
	return 1, nil
}

type fakeLog struct {
	ops     []*v1.Operation
	deleted []int64
}

func (f *fakeLog) Query(_ oplog.Query, fn func(*v1.Operation) error) error {
	for _, op := range f.ops {
		if err := fn(op); err != nil {
			return err
		}
	}
	return nil
}
func (f *fakeLog) Delete(ids ...int64) error { f.deleted = append(f.deleted, ids...); return nil }

const lockMsg = `forget: ... {"message":"unable to create lock in backend: repository is already locked by PID 3379"}`

func forgetOp(id, flow int64, plan string, start int64, status v1.OperationStatus, msg string) *v1.Operation {
	return &v1.Operation{
		Id: id, FlowId: flow, PlanId: plan, RepoId: "ftp", InstanceId: "i",
		UnixTimeStartMs: start, Status: status, DisplayMessage: msg,
		Op: &v1.Operation_OperationForget{OperationForget: &v1.OperationForget{}},
	}
}

func setup() (*fakeSched, *fakeLog) {
	keep := &v1.RetentionPolicy{Policy: &v1.RetentionPolicy_PolicyTimeBucketed{PolicyTimeBucketed: &v1.RetentionPolicy_TimeBucketedCounts{Daily: 7}}}
	sched := &fakeSched{cfg: &v1.Config{
		Instance: "i",
		Repos:    []*v1.Repo{{Id: "ftp"}},
		Plans: []*v1.Plan{
			{Id: "db", Repo: "ftp", Retention: keep},
			{Id: "keepall", Repo: "ftp", Retention: &v1.RetentionPolicy{Policy: &v1.RetentionPolicy_PolicyKeepAll{PolicyKeepAll: true}}},
		},
	}}
	log := &fakeLog{ops: []*v1.Operation{
		forgetOp(10, 1, "db", 1000, v1.OperationStatus_STATUS_ERROR, lockMsg),
		forgetOp(20, 2, "db", 2000, v1.OperationStatus_STATUS_ERROR, lockMsg),
		forgetOp(30, 3, "db", 3000, v1.OperationStatus_STATUS_ERROR, "forget: some other failure"),
		forgetOp(40, 4, "db", 4000, v1.OperationStatus_STATUS_SUCCESS, ""),
		forgetOp(50, 5, "keepall", 5000, v1.OperationStatus_STATUS_ERROR, lockMsg),
		forgetOp(60, 6, "gone", 6000, v1.OperationStatus_STATUS_ERROR, lockMsg),
	}}
	return sched, log
}

func TestRepairRetriesAndRemovesLockFailures(t *testing.T) {
	sched, log := setup()
	n, err := Repair(sched, log)
	if err != nil || n != 1 {
		t.Fatalf("Repair = %d, %v; want 1 plan", n, err)
	}
	task, ok := sched.scheduled[0].(*tasks.GenericOneoffTask)
	if !ok || task.PlanID() != "db" || task.FlowID != 2 {
		t.Fatalf("scheduled %#v, want forget for plan db in newest failed flow 2", sched.scheduled[0])
	}
	sched.callbacks[0](nil)
	slices.Sort(log.deleted)
	if !slices.Equal(log.deleted, []int64{10, 20}) {
		t.Fatalf("deleted %v, want only the lock failures [10 20]", log.deleted)
	}
}

func TestRepairKeepsFailuresWhenRetryFails(t *testing.T) {
	sched, log := setup()
	if _, err := Repair(sched, log); err != nil {
		t.Fatal(err)
	}
	sched.callbacks[0](errors.New("still locked"))
	if len(log.deleted) != 0 {
		t.Fatalf("deleted %v after failed retry", log.deleted)
	}
}
