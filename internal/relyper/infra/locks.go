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

	"github.com/garethgeorge/backrest/internal/relyper/lockrepair"
	"github.com/garethgeorge/backrest/pkg/restic"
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

// earlierHosts are the host names of earlier containers of this instance
// (recorded by lockrepair in the Backrest data directory, the parent of
// Deps.DataDir).
func (s *Service) earlierHosts(current string) map[string]bool {
	if s.d.DataDir == "" {
		return nil
	}
	return lockrepair.PreviousHosts(filepath.Dir(s.d.DataDir), current)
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
	locks := lockOwners(raw, host, s.earlierHosts(host), time.Now())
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
