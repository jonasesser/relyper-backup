// Relyper-owned: forget and prune wait for a lock instead of failing
// (relyper #100); locks of earlier containers are removed at start (#101);
// a dump with one storage request at a time (#103).
package repo

import (
	"context"
	"io"
	"strings"

	"github.com/garethgeorge/backrest/pkg/restic"
)

// relyperWaitForLock lets forget and prune (they need an exclusive lock)
// wait while a backup, check or restore test holds the repository, instead
// of failing at once with "repository is already locked". restic retries
// with a growing pause until the time is up.
var relyperWaitForLock = restic.WithFlags("--retry-lock", "15m")

// RemoveLocksOfHosts removes the repository's locks when every one of them
// was created on one of the given hosts (earlier containers of this
// instance, whose restic processes are gone with them). If any lock comes
// from another host, nothing is removed. It returns the removed locks
// (relyper #101).
//
// The lock functions do not take r.mu: a forget may hold it for minutes
// while it waits for exactly the lock that is to be removed.
func (r *RepoOrchestrator) RemoveLocksOfHosts(ctx context.Context, hosts map[string]bool) ([]restic.LockInfo, error) {
	ctx, flush := forwardResticLogs(ctx)
	defer flush()
	locks, err := r.repo.ListLocks(ctx)
	if err != nil || len(locks) == 0 {
		return nil, err
	}
	for _, l := range locks {
		if !hosts[l.Hostname] {
			return nil, nil
		}
	}
	if err := r.repo.RemoveAllLocks(ctx); err != nil {
		return nil, err
	}
	return locks, nil
}

// ListLocks returns the restic locks in the repository (relyper #101).
func (r *RepoOrchestrator) ListLocks(ctx context.Context) ([]restic.LockInfo, error) {
	return r.repo.ListLocks(ctx)
}

// RemoveAllLocks removes every restic lock of the repository, also those of
// running processes; callers check first that none runs (relyper #101).
func (r *RepoOrchestrator) RemoveAllLocks(ctx context.Context) error {
	ctx, flush := forwardResticLogs(ctx)
	defer flush()
	return r.repo.RemoveAllLocks(ctx)
}

// DumpOneAtATime is Dump with a single request to the storage at a time
// (restic -o rclone.connections=1 for rclone repositories). Some FTP
// servers answer parallel reads of the same pack file with "does not exist"
// (relyper #103); the restore test uses it when a normal download failed.
// For other repositories it is the same as Dump.
func (r *RepoOrchestrator) DumpOneAtATime(ctx context.Context, snapshotID, snapshotPath string, output io.Writer) error {
	ctx, flush := forwardResticLogs(ctx)
	defer flush()
	var opts []restic.GenericOption
	if strings.HasPrefix(r.repoConfig.GetUri(), "rclone:") {
		opts = append(opts, restic.WithFlags("-o", "rclone.connections=1"))
	}
	return r.repo.Dump(ctx, snapshotID, snapshotPath, output, opts...)
}
