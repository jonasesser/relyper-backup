// Relyper-owned: list and repair pack files (relyper #107).
package repo

import (
	"context"
	"io"
)

// ListPacks returns the IDs of all pack files; it takes no restic lock.
func (r *RepoOrchestrator) ListPacks(ctx context.Context) ([]string, error) {
	ctx, flush := forwardResticLogs(ctx)
	defer flush()
	return r.repo.ListPacks(ctx)
}

// RepairPacks runs "restic repair packs" for the given full pack IDs; restic
// keeps a copy of each pack in dir. It waits up to 15 minutes for running
// backups or tests to release the repository.
func (r *RepoOrchestrator) RepairPacks(ctx context.Context, ids []string, dir string, output io.Writer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, flush := forwardResticLogs(ctx)
	defer flush()
	return r.repo.RepairPacks(ctx, ids, dir, output, relyperWaitForLock)
}
