// Relyper-owned: the health overview shown at the top of the dashboard. It
// combines app protection, recent failures, running operations, the latest
// verified restores, repository checks and free storage. Every value is
// measured; nothing is estimated.
package infra

import (
	"context"
	"errors"
	"fmt"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// OpSummary is a short view of an operation.
type OpSummary struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	Plan    string `json:"plan,omitempty"`
	Repo    string `json:"repo"`
	Time    string `json:"time"`
	Message string `json:"message,omitempty"`
	// Hint says in plain words what a failure means, where that is known.
	Hint string `json:"hint,omitempty"`
	// Next is when the operation runs again.
	Next string `json:"next,omitempty"`
}

// PruneFailedHint explains a failed prune.
const PruneFailedHint = "Old data was not fully removed from the storage yet. Backups keep running."

// Overview is the dashboard health summary.
type Overview struct {
	GeneratedAt     string         `json:"generated_at"`
	Level           string         `json:"level"` // ready, at_risk, not_ready
	DockerAvailable bool           `json:"docker_available"`
	Apps            map[string]int `json:"apps"` // by protection
	AppsTotal       int            `json:"apps_total"`
	Failed24h       []OpSummary    `json:"failed_24h"`
	FailedCount24h  int            `json:"failed_count_24h"`
	// ResolvedCount24h: failures of the last 24 h that a later successful
	// run of the same kind, plan and repository fixed; not in FailedCount24h.
	ResolvedCount24h int              `json:"resolved_count_24h"`
	Running          []OpSummary      `json:"running"`
	LastBackup       *OpSummary       `json:"last_successful_backup,omitempty"`
	LastCheck        *OpSummary       `json:"last_successful_check,omitempty"`
	LastDBRestore    *VerifiedRestore `json:"last_verified_database_restore,omitempty"`
	LastFileRestore  *VerifiedRestore `json:"last_verified_file_restore,omitempty"`
	Repos            []RepoReadiness  `json:"repos"`
	Attention        []string         `json:"attention,omitempty"` // most important problems
	Backups24h       map[string]int   `json:"backups_24h"`         // success, warning, error
}

// VerifiedRestore is the latest successful restore test.
type VerifiedRestore struct {
	Subject string `json:"subject"` // app or plan
	Time    string `json:"time"`
}

func summarize(op *v1.Operation) OpSummary {
	t := op.UnixTimeEndMs
	if t == 0 {
		t = op.UnixTimeStartMs
	}
	return OpSummary{ID: op.Id, Kind: opKind(op), Plan: op.PlanId, Repo: op.RepoId, Time: fmtTime(time.UnixMilli(t)), Message: firstLine(op.DisplayMessage)}
}

// Overview builds the dashboard summary.
func (s *Service) Overview(ctx context.Context) (*Overview, error) {
	rd, err := s.Readiness(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	o := &Overview{GeneratedAt: fmtTime(now), Level: rd.Level, Apps: map[string]int{}, Repos: rd.Repos, Backups24h: map[string]int{},
		Failed24h: []OpSummary{}, Running: []OpSummary{}}
	if rd.Coverage != nil {
		o.DockerAvailable = rd.Coverage.Docker.Available
		for _, a := range rd.Coverage.Apps {
			if a.Kind == discovery.KindGroup {
				continue // tag groups repeat their members
			}
			o.Apps[a.Protection]++
			// relyper: apps without data and apps marked "no backup
			// wanted" need no backup, so they are not counted.
			if a.Protection != ProtSkipped && a.Protection != ProtNoData {
				o.AppsTotal++
			}
		}
		// One line per problem kind; the apps are listed on the
		// Infrastructure page.
		plural := func(n int, what string) string {
			if n == 1 {
				return "1 app " + what
			}
			return fmt.Sprintf("%d apps %s", n, what)
		}
		if n := o.Apps[ProtFailed]; n > 0 {
			o.Attention = append(o.Attention, plural(n, "with a failed backup"))
		}
		if n := o.Apps[ProtNone]; n > 0 {
			o.Attention = append(o.Attention, plural(n, "not protected"))
		}
	}
	if s.d.OpLog != nil {
		cfg, err := s.cfg()
		if err != nil {
			return nil, err
		}
		since := now.Add(-24 * time.Hour).UnixMilli()
		stop := errors.New("stop")
		n := 0
		// relyper #102: a failure that a later run of the same kind, plan and
		// repository fixed (e.g. a forget that failed on a lock and passed on
		// the retry, a check that passed later) is resolved and does not count.
		fixed := map[string]bool{}
		nextPrune := map[string]string{} // by repository
		_ = s.d.OpLog.Query(oplog.Query{}.SetInstanceID(cfg.Instance).SetReversed(true), func(op *v1.Operation) error {
			n++
			kind := opKind(op)
			if kind == "" || kind == "hook" {
				return nil
			}
			switch op.Status {
			case v1.OperationStatus_STATUS_INPROGRESS:
				if op.UnixTimeStartMs >= since || len(o.Running) < 5 {
					o.Running = append(o.Running, summarize(op))
				}
			case v1.OperationStatus_STATUS_PENDING:
				if kind == "prune" && nextPrune[op.RepoId] == "" {
					nextPrune[op.RepoId] = fmtTime(time.UnixMilli(op.UnixTimeStartMs))
				}
			case v1.OperationStatus_STATUS_ERROR:
				if fixed[kind+"\x00"+op.PlanId+"\x00"+op.RepoId] {
					if op.UnixTimeStartMs >= since {
						o.ResolvedCount24h++
					}
				} else if op.UnixTimeStartMs >= since {
					o.FailedCount24h++
					if len(o.Failed24h) < 5 {
						sum := summarize(op)
						if kind == "prune" {
							sum.Hint = PruneFailedHint
							// Operations come newest first: this check ran after it.
							if fixed["check\x00"+op.PlanId+"\x00"+op.RepoId] {
								sum.Hint += " A repository check since then found no errors."
							}
							sum.Next = nextPrune[op.RepoId]
						}
						o.Failed24h = append(o.Failed24h, sum)
					}
				}
			case v1.OperationStatus_STATUS_SUCCESS, v1.OperationStatus_STATUS_WARNING:
				fixed[kind+"\x00"+op.PlanId+"\x00"+op.RepoId] = true
				sum := summarize(op)
				if kind == "backup" && o.LastBackup == nil {
					o.LastBackup = &sum
				}
				if kind == "check" && op.Status == v1.OperationStatus_STATUS_SUCCESS && o.LastCheck == nil {
					o.LastCheck = &sum
				}
			}
			if kind == "backup" && op.UnixTimeStartMs >= since {
				switch op.Status {
				case v1.OperationStatus_STATUS_SUCCESS:
					o.Backups24h["success"]++
				case v1.OperationStatus_STATUS_WARNING:
					o.Backups24h["warning"]++
				case v1.OperationStatus_STATUS_ERROR:
					o.Backups24h["error"]++
				}
			}
			// Operations are returned newest first; stop once everything
			// recent and the latest successes are known.
			if (op.UnixTimeStartMs < since && o.LastBackup != nil && o.LastCheck != nil) || n > 20000 {
				return stop
			}
			return nil
		})
	}
	if o.FailedCount24h > 0 {
		o.Attention = append(o.Attention, "failed operations in the last 24 hours")
	}
	for _, r := range o.Repos {
		if r.Storage != nil && r.Storage.Low {
			o.Attention = append(o.Attention, "storage of "+r.Repo+" is almost full")
		}
	}
	if cfg, err := s.cfg(); err == nil {
		states := s.limitStates(cfg)
		for _, r := range cfg.Repos {
			switch states[r.Id] {
			case LimitReached:
				o.Attention = append(o.Attention, "storage limit of "+r.Id+" reached")
			case LimitWarning:
				o.Attention = append(o.Attention, "storage limit of "+r.Id+" almost reached")
			}
		}
	}
	if s.store != nil {
		o.LastDBRestore, o.LastFileRestore = s.store.lastVerified()
	}
	// relyper #108: restore tests and pack repairs are not operations of the
	// operation log; the dashboard lists them as running too.
	for _, r := range s.liveRuns() {
		if r.Running {
			o.Running = append(o.Running, OpSummary{Kind: r.Kind + " restore test", Time: r.Started, Message: r.Target})
		}
	}
	repairMu.Lock()
	for repo, r := range lastRepair {
		if r.State == "running" {
			o.Running = append(o.Running, OpSummary{Kind: "pack repair", Repo: repo, Time: r.Started, Message: fmt.Sprintf("%d pack(s)", len(r.Packs))})
		}
	}
	repairMu.Unlock()
	return o, nil
}
