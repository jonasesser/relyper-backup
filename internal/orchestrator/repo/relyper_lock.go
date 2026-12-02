// Relyper-owned: forget and prune wait for a lock instead of failing
// (relyper #100).
package repo

import "github.com/garethgeorge/backrest/pkg/restic"

// relyperWaitForLock lets forget and prune (they need an exclusive lock)
// wait while a backup, check or restore test holds the repository, instead
// of failing at once with "repository is already locked". restic retries
// with a growing pause until the time is up.
var relyperWaitForLock = restic.WithFlags("--retry-lock", "15m")
