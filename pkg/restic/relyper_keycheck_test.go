// Relyper-owned: tests for the key check (relyper #114).
package restic

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/garethgeorge/backrest/test/helpers"
)

func TestCheckPassword(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bin := helpers.ResticBinary(t)
	dir := t.TempDir()
	pwFile := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pwFile, []byte("server"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The configured password comes from a file, as with
	// RESTIC_PASSWORD_FILE in the repository's environment: the checked
	// password must win over it.
	r := NewRepo(bin, dir, WithFlags("--no-cache"), WithEnv("RESTIC_PASSWORD_FILE="+pwFile))
	if err := r.Init(ctx); err != nil {
		t.Fatal(err)
	}
	// A second key, like a recovery kit.
	kit := filepath.Join(t.TempDir(), "kit")
	if err := os.WriteFile(kit, []byte("kit-password"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-r", dir, "--no-cache", "key", "add", "--new-password-file", kit, "--user", "kit")
	cmd.Env = append(os.Environ(), "RESTIC_PASSWORD=server")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("key add: %v %s", err, out)
	}

	keys, err := r.CheckPassword(ctx, "server")
	if err != nil || len(keys) != 2 {
		t.Fatalf("server password: %v %v", keys, err)
	}
	keys, err = r.CheckPassword(ctx, "kit-password")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, k := range keys {
		found = found || (k.Current && k.UserName == "kit")
	}
	if !found {
		t.Fatalf("kit key not marked current: %+v", keys)
	}
	if _, err := r.CheckPassword(ctx, "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := NewRepo(bin, filepath.Join(dir, "missing"), WithFlags("--no-cache")).CheckPassword(ctx, "x"); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("missing repo: %v", err)
	}
	// Read-only: no lock was left and none was needed.
	if locks, err := r.ListLocks(ctx); err != nil || len(locks) != 0 {
		t.Fatalf("locks: %v %v", locks, err)
	}
}
