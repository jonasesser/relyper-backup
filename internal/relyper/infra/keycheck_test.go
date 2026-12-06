package infra

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/config"
	"github.com/garethgeorge/backrest/pkg/restic"
)

func TestCheckRepoKey(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "infra-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &v1.Config{Instance: "i", Repos: []*v1.Repo{{Id: "r1", Password: "server-pw"}, {Id: "r2"}}}
	s := &Service{d: Deps{Config: &config.MemoryStore{Config: cfg}}, store: st, busy: map[string]bool{}}
	s.keyCheck = func(_ context.Context, repo, pw string) ([]restic.KeyInfo, error) {
		switch pw {
		case "server-pw", "kit-pw":
			return []restic.KeyInfo{
				{ID: "aaaaaaaa1111", UserName: "root", Created: "2026-12-01 10:00:00", Current: pw == "server-pw"},
				{ID: "bbbbbbbb2222", UserName: "kit", HostName: "relyper-backup", Current: pw == "kit-pw"},
			}, nil
		case "offline":
			return nil, errors.New("connection refused")
		}
		return nil, restic.ErrWrongPassword
	}
	ctx := context.Background()

	if rec, _ := s.RepoKeyCheck("r1"); rec != nil {
		t.Fatal("no check yet")
	}
	rec, err := s.CheckRepoKey(ctx, "r1", "server-pw", "user:a")
	if err != nil || !rec.OK || rec.SameAsServer == nil || !*rec.SameAsServer || rec.KeyID != "aaaaaaaa" || rec.Keys != 2 {
		t.Fatalf("server key: %+v %v", rec, err)
	}
	if !strings.Contains(rec.KeyCreated, "T") || !strings.HasSuffix(rec.KeyCreated, "Z") {
		t.Fatalf("created must be RFC 3339: %q", rec.KeyCreated)
	}
	rec, err = s.CheckRepoKey(ctx, "r1", "kit-pw", "user:a")
	if err != nil || !rec.OK || *rec.SameAsServer || rec.KeyUser != "kit" {
		t.Fatalf("other key: %+v %v", rec, err)
	}
	rec, err = s.CheckRepoKey(ctx, "r1", "nope", "user:a")
	if err != nil || rec.OK || rec.SameAsServer != nil {
		t.Fatalf("wrong password: %+v %v", rec, err)
	}
	// No password in the configuration: no comparison.
	rec, err = s.CheckRepoKey(ctx, "r2", "server-pw", "user:a")
	if err != nil || !rec.OK || rec.SameAsServer != nil {
		t.Fatalf("no configured password: %+v %v", rec, err)
	}
	// An unreachable storage is an error and keeps the last result.
	if _, err := s.CheckRepoKey(ctx, "r1", "offline", "user:a"); err == nil {
		t.Fatal("want error")
	}
	if last, _ := s.RepoKeyCheck("r1"); last == nil || last.OK {
		t.Fatalf("last result must stay the wrong password: %+v", last)
	}
	if _, err := s.CheckRepoKey(ctx, "missing", "x", "user:a"); err == nil {
		t.Fatal("unknown repository")
	}
	if _, err := s.CheckRepoKey(ctx, "r1", "", "user:a"); err == nil {
		t.Fatal("empty password")
	}

	// The result is persisted, the password is not.
	b, _ := os.ReadFile(filepath.Join(dir, "infra-state.json"))
	for _, pw := range []string{"server-pw", "kit-pw", "nope"} {
		if strings.Contains(string(b), pw) {
			t.Fatalf("state file contains a password: %s", b)
		}
	}
	st2, _ := openStore(filepath.Join(dir, "infra-state.json"))
	if r, ok := st2.keyCheck("r1"); !ok || r.OK {
		t.Fatalf("reloaded: %+v", r)
	}

	// Attempt limit per repository.
	for i := 0; i < keyCheckMaxAttempts; i++ {
		_, _ = s.CheckRepoKey(ctx, "r2", "nope", "user:a")
	}
	if _, err := s.CheckRepoKey(ctx, "r2", "server-pw", "user:a"); !errors.Is(err, ErrKeyCheckLimit) {
		t.Fatalf("want limit, got %v", err)
	}
}
