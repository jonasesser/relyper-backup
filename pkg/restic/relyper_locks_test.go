// Relyper-owned: tests for reading and removing locks (relyper #101).
package restic

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/garethgeorge/backrest/test/helpers"
)

func TestListAndRemoveLocks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bin := helpers.ResticBinary(t)
	dir := t.TempDir()
	r := NewRepo(bin, dir, WithFlags("--no-cache"), WithEnv("RESTIC_PASSWORD=test"))
	if err := r.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if locks, err := r.ListLocks(ctx); err != nil || len(locks) != 0 {
		t.Fatalf("empty repo: %v %v", locks, err)
	}

	// A backup from stdin holds a lock while it waits for input.
	cmd := exec.Command(bin, "-r", dir, "--no-cache", "backup", "--stdin")
	cmd.Env = append(os.Environ(), "RESTIC_PASSWORD=test")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	var locks []LockInfo
	for i := 0; i < 100 && len(locks) == 0; i++ {
		time.Sleep(100 * time.Millisecond)
		locks, err = r.ListLocks(ctx)
		if err != nil {
			t.Fatal(err)
		}
	}
	host, _ := os.Hostname()
	if len(locks) != 1 || locks[0].Hostname != host || locks[0].PID != cmd.Process.Pid || locks[0].Exclusive || locks[0].ID == "" || time.Since(locks[0].Time) > time.Minute {
		t.Fatalf("lock: %+v (pid %d)", locks, cmd.Process.Pid)
	}
	if err := r.RemoveAllLocks(ctx); err != nil {
		t.Fatal(err)
	}
	if locks, err := r.ListLocks(ctx); err != nil || len(locks) != 0 {
		t.Fatalf("after remove: %v %v", locks, err)
	}
}
