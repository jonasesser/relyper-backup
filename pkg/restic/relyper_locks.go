// Relyper-owned: read the locks of a repository and remove them, so that
// locks left by an earlier container of the same Relyper Backup instance
// can be cleared at start (relyper #101).
package restic

import (
	"bytes"
	"context"
	"strings"
	"time"
)

// LockInfo is one restic lock file.
type LockInfo struct {
	ID        string    `json:"-"`
	Time      time.Time `json:"time"`
	Exclusive bool      `json:"exclusive"`
	Hostname  string    `json:"hostname"`
	Username  string    `json:"username"`
	PID       int       `json:"pid"`
}

// ListLocks returns the locks in the repository. It takes no lock itself.
func (r *Repo) ListLocks(ctx context.Context, opts ...GenericOption) ([]LockInfo, error) {
	errorCollector := errorMessageCollector{}
	out := bytes.NewBuffer(nil)
	cmd := r.commandWithContext(ctx, []string{"list", "locks", "--no-lock"}, opts...)
	r.handleOutput(cmd, withAllTo(&errorCollector), withStdOutTo(out), withLogWriterFromContext(ctx))
	if err := cmd.Run(); err != nil {
		return nil, errorCollector.AddCmdOutputToError(cmd, err)
	}
	var locks []LockInfo
	for _, id := range strings.Fields(out.String()) {
		if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
			continue // not a lock ID (e.g. a notice line)
		}
		var l LockInfo
		raw := bytes.NewBuffer(nil)
		ec := errorMessageCollector{}
		c := r.commandWithContext(ctx, []string{"cat", "lock", id, "--no-lock"}, opts...)
		r.handleOutput(c, withAllTo(&ec), withStdOutTo(raw))
		if err := c.Run(); err != nil {
			// The lock was removed in the meantime.
			continue
		}
		if _, _, err := parseJSONSkippingWarnings(raw.Bytes(), &l); err != nil {
			continue
		}
		l.ID = id
		locks = append(locks, l)
	}
	return locks, nil
}

// RemoveAllLocks runs "restic unlock --remove-all": it removes every lock,
// also those of running restic processes. Only call it when all locks are
// known to belong to processes that no longer exist.
func (r *Repo) RemoveAllLocks(ctx context.Context, opts ...GenericOption) error {
	return r.Unlock(ctx, append(opts, WithFlags("--remove-all"))...)
}
