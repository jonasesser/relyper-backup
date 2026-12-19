// Relyper-owned file (not part of upstream Backrest).

package restic

import (
	"context"
	"os/exec"
)

type relyperStartHookKey struct{}

// WithStartHook returns a context that makes commands with progress output
// (backup, restore) call fn with the restic process id right after restic
// has started. Relyper uses it to measure what restic sends to the storage
// (internal/relyper/livetransfer).
func WithStartHook(ctx context.Context, fn func(pid int)) context.Context {
	return context.WithValue(ctx, relyperStartHookKey{}, fn)
}

// relyperRun is cmd.Run with the start hook of ctx called in between.
func relyperRun(ctx context.Context, cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	if fn, ok := ctx.Value(relyperStartHookKey{}).(func(pid int)); ok && fn != nil && cmd.Process != nil {
		fn(cmd.Process.Pid)
	}
	return cmd.Wait()
}
