// Relyper-owned: test whether a password opens the repository (relyper
// #114).
package repo

import (
	"context"

	"github.com/garethgeorge/backrest/pkg/restic"
)

// CheckPassword tests password against the repository without writing to
// it (see restic.Repo.CheckPassword). It does not take r.mu: it changes
// nothing and may run next to a backup.
func (r *RepoOrchestrator) CheckPassword(ctx context.Context, password string) ([]restic.KeyInfo, error) {
	return r.repo.CheckPassword(ctx, password)
}
