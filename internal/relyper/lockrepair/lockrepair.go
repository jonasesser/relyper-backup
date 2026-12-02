// Package lockrepair is Relyper-owned (not part of upstream Backrest).
//
// It repairs the aftermath of stale restic locks (#84, #85). Before #84 a
// restic process that was killed left its lock in the repository, and every
// later forget (the retention cleanup after a backup) failed with "repository
// is already locked". The backups themselves were saved, but each one was
// shown with "!".
//
// On start, Repair finds those failed forget operations, runs the cleanup
// once more per plan (the forget task removes stale locks first) and, when
// that succeeds, deletes the failed attempts from the operation log, because
// the cleanup they stand for has now been done. If the retry fails, nothing
// is deleted and the next start tries again.
package lockrepair

import (
	"context"
	"os"
	"strings"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/orchestrator/tasks"
	"go.uber.org/zap"
)

// Scheduler is the part of the orchestrator Repair needs.
type Scheduler interface {
	Config() *v1.Config
	GetRepo(repoID string) (*v1.Repo, error)
	ScheduleTask(t tasks.Task, priority int, callbacks ...func(error)) (int64, error)
}

// OpLog is the part of the operation log Repair needs.
type OpLog interface {
	Query(q oplog.Query, f func(*v1.Operation) error) error
	Delete(opID ...int64) error
}

// IsLockFailure reports whether op is a forget that failed only because the
// repository was locked.
func IsLockFailure(op *v1.Operation) bool {
	if op.GetStatus() != v1.OperationStatus_STATUS_ERROR || op.GetOperationForget() == nil {
		return false
	}
	msg := op.GetDisplayMessage()
	return strings.Contains(msg, "repository is already locked") ||
		strings.Contains(msg, "unable to create lock") ||
		// relyper #102: a forget (often one waiting for a lock) cut off by a
		// restart or redeploy; the retry does the cleanup again.
		strings.Contains(msg, "incomplete when orchestrator was restarted")
}

type planFailures struct {
	repoID    string
	planID    string
	newestOp  *v1.Operation
	failedIDs []int64
}

// Repair schedules one cleanup per plan that has lock-failed forget
// operations. It returns the number of plans scheduled.
func Repair(sched Scheduler, log OpLog) (int, error) {
	cfg := sched.Config()
	byPlan := map[string]*planFailures{}
	var order []string
	err := log.Query(oplog.Query{}.SetInstanceID(cfg.GetInstance()), func(op *v1.Operation) error {
		if !IsLockFailure(op) || op.GetPlanId() == "" || op.GetPlanId() == tasks.PlanForSystemTasks {
			return nil
		}
		key := op.GetRepoId() + "\x00" + op.GetPlanId()
		pf := byPlan[key]
		if pf == nil {
			pf = &planFailures{repoID: op.GetRepoId(), planID: op.GetPlanId()}
			byPlan[key] = pf
			order = append(order, key)
		}
		pf.failedIDs = append(pf.failedIDs, op.GetId())
		if pf.newestOp == nil || op.GetUnixTimeStartMs() > pf.newestOp.GetUnixTimeStartMs() {
			pf.newestOp = op
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	scheduled := 0
	for _, key := range order {
		pf := byPlan[key]
		if !planHasRetention(cfg, pf.planID, pf.repoID) {
			continue // plan removed, moved or keeps everything: leave history as it is
		}
		repo, err := sched.GetRepo(pf.repoID)
		if err != nil {
			continue
		}
		ids := pf.failedIDs
		planID := pf.planID
		task := tasks.NewOneoffForgetTask(repo, planID, pf.newestOp.GetFlowId(), time.Now())
		if _, err := sched.ScheduleTask(task, tasks.TaskPriorityForget, func(err error) {
			if err != nil {
				zap.S().Warnf("relyper: retried cleanup for plan %q failed, keeping %d failed attempts: %v", planID, len(ids), err)
				return
			}
			if err := log.Delete(ids...); err != nil {
				zap.S().Warnf("relyper: remove %d failed cleanup attempts of plan %q: %v", len(ids), planID, err)
				return
			}
			zap.S().Infof("relyper: cleanup for plan %q done, removed %d attempts that failed on a stale repository lock", planID, len(ids))
		}); err != nil {
			zap.S().Warnf("relyper: schedule cleanup retry for plan %q: %v", planID, err)
			continue
		}
		scheduled++
	}
	return scheduled, nil
}

// planHasRetention reports whether the plan still exists in the same repo and
// has a retention policy that makes a backup run a forget.
func planHasRetention(cfg *v1.Config, planID, repoID string) bool {
	for _, p := range cfg.GetPlans() {
		if p.GetId() != planID {
			continue
		}
		if p.GetRepo() != repoID || p.GetRetention() == nil {
			return false
		}
		_, keepAll := p.GetRetention().GetPolicy().(*v1.RetentionPolicy_PolicyKeepAll)
		return !keepAll
	}
	return false
}

// RunAfter calls Repair after delay, so that start-up configuration changes
// (which reset the task queue) are done first, and then every Interval, so
// that a forget that failed on a lock while the server runs (e.g. during a
// long restore test) is retried and its red mark goes away (relyper #100).
//
// relyper #101: before the first run, locks left by earlier containers of
// this instance are removed (see ClearOwnLocks); dataDir keeps their names.
func RunAfter(ctx context.Context, delay time.Duration, sched Scheduler, log OpLog, dataDir string) {
	var previous map[string]bool
	if host, err := os.Hostname(); err == nil && dataDir != "" {
		previous = recordHost(dataDir, host)
	}
	wait := delay
	first := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = Interval
		if first {
			first = false
			if orch, ok := sched.(RepoOrchestrators); ok {
				ClearOwnLocks(ctx, orch, previous)
			}
		}
		n, err := Repair(sched, log)
		if err != nil {
			zap.S().Warnf("relyper: look for cleanups that failed on a repository lock: %v", err)
			continue
		}
		if n > 0 {
			zap.S().Infof("relyper: retrying the cleanup of %d plan(s) that failed on a repository lock", n)
		}
	}
}

// Interval is how often Repair runs after the first time.
const Interval = 30 * time.Minute

// StartDelay is how long after start Repair runs.
const StartDelay = 30 * time.Second
