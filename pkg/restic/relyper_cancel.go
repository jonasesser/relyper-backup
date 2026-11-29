// Relyper-owned file (not part of upstream Backrest).

package restic

import (
	"os"
	"os/exec"
	"time"
)

// relyperCancelGrace is how long restic gets after an interrupt to finish
// and remove its repository lock before it is killed.
const relyperCancelGrace = 30 * time.Second

// relyperGracefulCancel makes a cancelled context interrupt restic instead
// of killing it. exec.CommandContext sends SIGKILL by default; restic then
// cannot remove its lock file, and the stale lock blocks every later forget,
// prune and check (exclusive locks) until someone runs `restic unlock`.
// On SIGINT restic stops and removes its lock. If the signal cannot be sent
// (Windows), or restic does not exit within the grace period, it is killed.
func relyperGracefulCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = relyperCancelGrace
}
