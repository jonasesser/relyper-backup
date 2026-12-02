// Relyper-owned: show the restic locks of a repository and remove locks
// that no running process holds any more (relyper #101).
package infra

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/docker"
	"github.com/garethgeorge/backrest/internal/relyper/lockrepair"
	"github.com/garethgeorge/backrest/pkg/restic"
	"go.uber.org/zap"
)

// Owners of a lock.
const (
	// LockThisContainer: a restic process of this running Relyper Backup
	// holds the lock (backup, check, restore test). Never removed.
	LockThisContainer = "this_container"
	// LockEarlierContainer: an earlier container of this instance (before a
	// redeploy or restart) created it; that process is gone.
	LockEarlierContainer = "earlier_container"
	// LockOtherComputer: another computer or program created it; it may
	// still be working.
	LockOtherComputer = "other_computer"
)

// RepoLock is one restic lock as shown to the user.
type RepoLock struct {
	Created    string  `json:"created"`
	AgeMinutes float64 `json:"age_minutes"`
	Exclusive  bool    `json:"exclusive"`
	Host       string  `json:"host"`
	User       string  `json:"user,omitempty"`
	PID        int     `json:"pid"`
	Owner      string  `json:"owner"`
	// Stale: the process that holds it is known to be gone (an earlier
	// container of this instance).
	Stale bool `json:"stale"`
}

// RepoLocks is the lock state of a repository.
type RepoLocks struct {
	Repo  string     `json:"repo"`
	Locks []RepoLock `json:"locks"`
	// Token identifies exactly this set of locks; RemoveRepoLocks removes
	// nothing if the locks changed since (a new backup started).
	Token string `json:"token,omitempty"`
	// CanRemove tells whether removing is allowed now; Reason says why not.
	CanRemove bool   `json:"can_remove"`
	Reason    string `json:"reason,omitempty"`
	// Warning is set when a lock may belong to a process that still works.
	Warning string `json:"warning,omitempty"`
}

// RemovedLocks is the result of RemoveRepoLocks.
type RemovedLocks struct {
	Repo    string     `json:"repo"`
	Removed []RepoLock `json:"removed"`
	Message string     `json:"message"`
}

// ErrLocksChanged: the locks differ from those the user confirmed.
var ErrLocksChanged = errors.New("the locks changed since they were shown; look at them again")

func lockToken(locks []restic.LockInfo) string {
	ids := make([]string, 0, len(locks))
	for _, l := range locks {
		ids = append(ids, l.ID)
	}
	sort.Strings(ids)
	sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
	return hex.EncodeToString(sum[:8])
}

// lockOwners classifies locks by the host name restic stored in them.
func lockOwners(locks []restic.LockInfo, current string, earlier map[string]bool, now time.Time) []RepoLock {
	out := make([]RepoLock, 0, len(locks))
	for _, l := range locks {
		owner := LockOtherComputer
		switch {
		case l.Hostname == current:
			owner = LockThisContainer
		case earlier[l.Hostname]:
			owner = LockEarlierContainer
		}
		out = append(out, RepoLock{
			Created:    fmtTime(l.Time),
			AgeMinutes: float64(int(now.Sub(l.Time).Minutes()*10)) / 10,
			Exclusive:  l.Exclusive,
			Host:       l.Hostname,
			User:       l.Username,
			PID:        l.PID,
			Owner:      owner,
			Stale:      owner == LockEarlierContainer,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created < out[j].Created })
	return out
}

// lockVerdict decides whether the locks may be removed now.
func lockVerdict(locks []RepoLock, testRunning bool) (ok bool, reason, warning string) {
	if len(locks) == 0 {
		return false, "The repository has no locks.", ""
	}
	if testRunning {
		return false, "A restore test is running; wait until it is done.", ""
	}
	other := 0
	for _, l := range locks {
		switch l.Owner {
		case LockThisContainer:
			return false, fmt.Sprintf("Relyper Backup itself is working in this repository right now (process %d). The lock goes away when that operation ends.", l.PID), ""
		case LockOtherComputer:
			other++
		}
	}
	if other > 0 {
		warning = "At least one lock comes from another computer or program. Remove it only if nothing runs there against this repository any more; otherwise that backup can be damaged."
	}
	return true, "", warning
}

func (s *Service) repoOrchestrator(repoID string) (interface {
	ListLocks(ctx context.Context) ([]restic.LockInfo, error)
	RemoveAllLocks(ctx context.Context) error
}, error) {
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	found := false
	for _, r := range cfg.Repos {
		found = found || r.Id == repoID
	}
	if !found {
		return nil, fmt.Errorf("repository %q not found", repoID)
	}
	if s.d.Orchestrator == nil {
		return nil, errors.New("no orchestrator")
	}
	return s.d.Orchestrator.GetRepoOrchestrator(repoID)
}

func (s *Service) anyTestRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.runs {
		if r != nil && r.Running {
			return true
		}
	}
	return false
}

// earlierHosts are the host names of earlier containers of this instance:
// those recorded by lockrepair in the Backrest data directory (the parent of
// Deps.DataDir), and those Docker still knows as stopped containers of the
// same Swarm service or Compose service (relyper #102), so locks of
// containers from before the host list existed are recognized too.
func (s *Service) earlierHosts(ctx context.Context, current string) map[string]bool {
	out := map[string]bool{}
	if s.d.DataDir != "" {
		for h := range lockrepair.PreviousHosts(filepath.Dir(s.d.DataDir), current) {
			out[h] = true
		}
	}
	if s.docker != nil && current != "" {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		tasks, err := s.docker.ListAllTasks(cctx)
		if err != nil {
			zap.S().Debugf("relyper: list swarm tasks for lock owners: %v", err)
		}
		containers, err := s.docker.ListContainers(cctx)
		if err != nil {
			zap.S().Debugf("relyper: list containers for lock owners: %v", err)
		}
		for h := range goneSiblings(current, tasks, containers) {
			out[h] = true
		}
	}
	return out
}

// shortID is the host name Docker gives a container: the first 12
// characters of its ID.
func shortID(id string) string {
	if len(id) < 12 {
		return ""
	}
	return id[:12]
}

// goneSiblings returns the host names of containers that ran the same
// Swarm service or Compose service as the current container (whose host
// name is current) and do not run any more. A restic process in such a
// container is gone with it.
func goneSiblings(current string, tasks []docker.Task, containers []docker.ContainerSummary) map[string]bool {
	out := map[string]bool{}
	service := ""
	for _, t := range tasks {
		if shortID(t.Status.ContainerStatus.ContainerID) == current {
			service = t.ServiceID
		}
	}
	if service != "" {
		for _, t := range tasks {
			h := shortID(t.Status.ContainerStatus.ContainerID)
			if t.ServiceID == service && h != "" && h != current && t.Status.State != "running" {
				out[h] = true
			}
		}
	}
	var project, svc string
	for _, c := range containers {
		if shortID(c.ID) == current {
			project, svc = c.Labels["com.docker.compose.project"], c.Labels["com.docker.compose.service"]
		}
	}
	if project != "" && svc != "" {
		for _, c := range containers {
			h := shortID(c.ID)
			if h != "" && h != current && c.State != "running" &&
				c.Labels["com.docker.compose.project"] == project && c.Labels["com.docker.compose.service"] == svc {
				out[h] = true
			}
		}
	}
	return out
}

// CleanStaleLocks removes, in every repository of this instance, the locks
// when all of them come from earlier containers of this instance (relyper
// #102). It runs at start and then every few minutes, so a forget that
// waits for such a lock goes on without anyone stepping in. A repository
// with any other lock is left alone.
func (s *Service) CleanStaleLocks(ctx context.Context) {
	cfg, err := s.cfg()
	if err != nil || s.d.Orchestrator == nil {
		return
	}
	for _, r := range cfg.Repos {
		if ctx.Err() != nil {
			return
		}
		if r.GetOriginInstanceId() != "" && r.GetOriginInstanceId() != cfg.GetInstance() {
			continue
		}
		cur, raw, err := s.readLocks(ctx, r.Id)
		if err != nil || len(raw) == 0 {
			continue
		}
		all := true
		for _, l := range cur.Locks {
			all = all && l.Owner == LockEarlierContainer
		}
		if !all {
			continue
		}
		if _, err := s.RemoveRepoLocks(ctx, r.Id, cur.Token, "system:stale-lock-cleanup"); err != nil {
			zap.S().Warnf("relyper: remove locks of earlier containers in repo %q: %v", r.Id, err)
			continue
		}
		zap.S().Infof("relyper: removed %d lock(s) of earlier containers in repo %q", len(raw), r.Id)
	}
}

// staleLockInterval is how often CleanStaleLocks runs.
const staleLockInterval = 10 * time.Minute

func (s *Service) runStaleLockCleanup(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Minute):
	}
	t := time.NewTicker(staleLockInterval)
	defer t.Stop()
	for {
		s.CleanStaleLocks(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) readLocks(ctx context.Context, repoID string) (*RepoLocks, []restic.LockInfo, error) {
	ro, err := s.repoOrchestrator(repoID)
	if err != nil {
		return nil, nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	raw, err := ro.ListLocks(cctx)
	if err != nil {
		return nil, nil, fmt.Errorf("read the locks: %w", err)
	}
	host, _ := os.Hostname()
	locks := lockOwners(raw, host, s.earlierHosts(ctx, host), time.Now())
	ok, reason, warning := lockVerdict(locks, s.anyTestRunning())
	out := &RepoLocks{Repo: repoID, Locks: locks, CanRemove: ok, Reason: reason, Warning: warning}
	if len(raw) > 0 {
		out.Token = lockToken(raw)
	}
	return out, raw, nil
}

// RepoLocks lists the locks of a repository with their owner.
func (s *Service) RepoLocks(ctx context.Context, repoID string) (*RepoLocks, error) {
	out, _, err := s.readLocks(ctx, repoID)
	return out, err
}

// RemoveRepoLocks removes all locks of a repository (restic unlock
// --remove-all). It reads the locks again first and refuses when they
// differ from token (the set the user confirmed), when a restic process of
// this container holds one, or when a restore test runs.
func (s *Service) RemoveRepoLocks(ctx context.Context, repoID, token, actor string) (*RemovedLocks, error) {
	cur, raw, err := s.readLocks(ctx, repoID)
	if err != nil {
		return nil, err
	}
	if token == "" || cur.Token != token {
		s.record(actor, "remove_repository_locks", "refused", fmt.Sprintf("repo %s: locks changed", repoID))
		return nil, ErrLocksChanged
	}
	if !cur.CanRemove {
		s.record(actor, "remove_repository_locks", "refused", fmt.Sprintf("repo %s: %s", repoID, cur.Reason))
		return nil, errors.New(cur.Reason)
	}
	ro, err := s.repoOrchestrator(repoID)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := ro.RemoveAllLocks(cctx); err != nil {
		s.record(actor, "remove_repository_locks", "failed", fmt.Sprintf("repo %s: %v", repoID, err))
		return nil, fmt.Errorf("remove the locks: %w", err)
	}
	var desc []string
	for _, l := range cur.Locks {
		desc = append(desc, fmt.Sprintf("%s pid %d since %s", l.Host, l.PID, l.Created))
	}
	msg := fmt.Sprintf("removed %d lock(s) in repo %s: %s", len(raw), repoID, strings.Join(desc, ", "))
	s.record(actor, "remove_repository_locks", "ok", msg)
	return &RemovedLocks{Repo: repoID, Removed: cur.Locks, Message: fmt.Sprintf("Removed %d lock(s). Waiting operations continue now.", len(raw))}, nil
}
