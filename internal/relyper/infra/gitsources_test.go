package infra

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFindGitSources(t *testing.T) {
	root := t.TempDir()
	mk := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mk("a/.git/config", "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = https://user:secret-token@github.com/org/a.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n")
	mk("a/.git/HEAD", "ref: refs/heads/main\n")
	mk("a/.git/refs/heads/main", "1111111111111111111111111111111111111111\n")
	mk("a/sub/.git/HEAD", "x") // inside a checkout: not scanned
	mk("group/b/.git/config", "[remote \"up\"]\n\turl = git@gitlab.example:grp/b.git\n")
	mk("group/b/.git/HEAD", "ref: refs/heads/dev\n")
	mk("group/b/.git/packed-refs", "# pack-refs\n2222222222222222222222222222222222222222 refs/heads/dev\n")
	mk("plain/file", "x")
	got := findGitSources(context.Background(), []string{root}, 10*time.Second)
	if len(got) != 2 {
		t.Fatalf("sources: %+v", got)
	}
	a, b := got[0], got[1]
	if a.Path != filepath.Join(root, "a") || a.Remotes["origin"] != "https://github.com/org/a.git" || a.Branch != "main" || a.Commit != "1111111111111111111111111111111111111111" {
		t.Fatalf("a: %+v", a)
	}
	if b.Remotes["up"] != "git@gitlab.example:grp/b.git" || b.Branch != "dev" || b.Commit != "2222222222222222222222222222222222222222" {
		t.Fatalf("b: %+v", b)
	}
}
