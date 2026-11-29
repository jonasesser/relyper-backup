// Relyper-owned file (not part of upstream Backrest).

package restic

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A cancelled command must get SIGINT (so restic can remove its lock), not
// SIGKILL.
func TestRelyperGracefulCancelInterrupts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGINT on windows")
	}
	marker := filepath.Join(t.TempDir(), "cleaned-up")
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "sh", "-c",
		`trap 'touch "$0"; exit 130' INT; echo ready; while true; do sleep 0.1; done`, marker)
	relyperGracefulCancel(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := out.Read(buf); err != nil {
		t.Fatal(err)
	}
	cancel()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not stop after interrupt")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("interrupt handler did not run: %v", err)
	}
}
