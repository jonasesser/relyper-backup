package discovery

import (
	"context"
	"net/http"
	"net/http/httptest"

	"github.com/garethgeorge/backrest/internal/relyper/docker"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com", "GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com",
		"GIT_AUTHOR_DATE=2026-11-30T10:00:00+01:00", "GIT_COMMITTER_DATE=2026-11-30T10:00:00+01:00", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRepo(t *testing.T) (string, string) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0o644)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "Deploy shop\n\nlonger text")
	return dir, git(t, dir, "rev-parse", "HEAD")
}

func TestReadGitLooseAndPacked(t *testing.T) {
	dir, sha := newRepo(t)
	git(t, dir, "remote", "add", "origin", "https://x-access-token:ghs_SECRET@github.com/acme/shop.git?token=abc")
	for _, packed := range []bool{false, true} {
		if packed {
			git(t, dir, "gc", "-q", "--aggressive")
			if _, err := os.Stat(filepath.Join(dir, ".git", "objects", sha[:2], sha[2:])); err == nil {
				t.Fatal("object still loose after gc")
			}
		}
		g := ReadGit(dir)
		if g == nil {
			t.Fatal("no git source")
		}
		if g.URL != "https://github.com/acme/shop.git" || g.Branch != "main" || g.Commit != sha {
			t.Fatalf("packed=%v: %+v", packed, g)
		}
		if g.Subject != "Deploy shop" || g.Author != "Ada" || g.CommitTime != "2026-11-30T10:00:00+01:00" || g.UpdatedAt == "" {
			t.Fatalf("packed=%v commit details: %+v", packed, g)
		}
		if strings.Contains(g.URL, "SECRET") || strings.Contains(g.URL, "abc") {
			t.Fatal("credentials leaked")
		}
	}
}

func TestReadGitDetachedFetchHead(t *testing.T) {
	dir, sha := newRepo(t)
	gd := filepath.Join(dir, ".git")
	os.WriteFile(filepath.Join(gd, "HEAD"), []byte(sha+"\n"), 0o644)
	os.Remove(filepath.Join(gd, "refs", "heads", "main"))
	os.WriteFile(filepath.Join(gd, "FETCH_HEAD"), []byte(sha+"\t\tbranch 'release' of https://user:pw@gitlab.example.com/team/app\n"), 0o644)
	g := ReadGit(dir)
	if g == nil || g.Branch != "release" || g.URL != "https://gitlab.example.com/team/app" || g.Commit != sha {
		t.Fatalf("%+v", g)
	}
}

func TestReadGitNone(t *testing.T) {
	if ReadGit(t.TempDir()) != nil {
		t.Fatal("expected nil")
	}
}

func TestCleanGitURL(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:acme/shop.git":          "git@github.com:acme/shop.git",
		"ssh://deploy:pw@host.example/repo.git": "ssh://host.example/repo.git",
		"https://token@github.com/a/b":          "https://github.com/a/b",
		"user:pw@host:repo":                     "",
		"https://github.com/a/b with space":     "",
		"":                                      "",
	} {
		if got := cleanGitURL(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestSplitImageAndOrigin(t *testing.T) {
	cases := [][4]string{
		{"nginx", "nginx", "latest", ""},
		{"ghcr.io/open-webui/open-webui:0.8.5", "ghcr.io/open-webui/open-webui", "0.8.5", ""},
		{"localhost:5000/app:1@sha256:abc", "localhost:5000/app", "1", "sha256:abc"},
	}
	for _, c := range cases {
		n, tag, d := SplitImage(c[0])
		if n != c[1] || tag != c[2] || d != c[3] {
			t.Errorf("%s: %s %s %s", c[0], n, tag, d)
		}
	}
	if refDigest("redis:7@sha256:abc") != "redis@sha256:abc" || refDigest("redis:7") != "" {
		t.Error("refDigest")
	}
	if pickDigest("postgres:17", []string{"mirror.example/x@sha256:1", "postgres@sha256:2"}) != "postgres@sha256:2" {
		t.Error("pickDigest")
	}
	built := App{Services: []Service{{Image: "easypanel/hosting/budget:latest"}}}
	img := App{Services: []Service{{Image: "postgres:17"}}}
	git := App{Git: []GitSource{{Commit: "x"}}, Services: built.Services}
	if built.Origin() != OriginBuilt || img.Origin() != OriginImage || git.Origin() != OriginGit {
		t.Error("origin")
	}
	if BuiltOnHost("easypanel/easypanel:latest") {
		t.Error("easypanel itself is from a registry")
	}
}

func TestFindGitEasypanelAndCompose(t *testing.T) {
	root := t.TempDir()
	code := filepath.Join(root, "ep", "projects", "hosting", "budget", "code")
	os.MkdirAll(code, 0o755)
	repo, sha := newRepo(t)
	os.Rename(filepath.Join(repo, ".git"), filepath.Join(code, ".git"))
	compose, sha2 := newRepo(t)
	sub := filepath.Join(compose, "deploy")
	os.MkdirAll(sub, 0o755)
	inv := &Inventory{
		Docker: Host{EasypanelConfig: []DeploymentFile{{HostPath: "/etc/easypanel", BackupPath: filepath.Join(root, "ep")}}},
		Apps: []App{
			{ID: "easypanel:hosting_budget", Name: "budget", Kind: KindEasypanel, Project: "hosting", Services: []Service{{Name: "budget"}}},
			{ID: "compose:shop", Name: "shop", Kind: KindCompose, ConfigDirs: []DeploymentFile{{HostPath: "/srv/shop/deploy", BackupPath: sub}}},
		},
	}
	findGit(inv)
	g := inv.Apps[0].Git
	if len(g) != 1 || g[0].Commit != sha || g[0].Service != "budget" || g[0].Path != "/etc/easypanel/projects/hosting/budget/code" {
		t.Fatalf("easypanel: %+v", g)
	}
	g = inv.Apps[1].Git
	if len(g) != 1 || g[0].Commit != sha2 || g[0].Path != "/srv/shop" {
		t.Fatalf("compose: %+v", g)
	}
	grp := merge("group:x", "x", KindGroup, []*App{&inv.Apps[0], &inv.Apps[1]}, true)
	if len(grp.Git) != 2 || grp.Git[0].Service != "budget.budget" || grp.Git[1].Service != "shop" {
		t.Fatalf("group: %+v", grp.Git)
	}
}

func TestFindImagesRefusedByOldGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/images/") {
			http.Error(w, `{"message":"not allowed"}`, http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	c, err := docker.New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	apps := []App{{Services: []Service{{Image: "redis:7", ImageID: "sha256:0123ef"}}}}
	if !findImages(context.Background(), c, apps) || apps[0].Services[0].ImageDigest != "" {
		t.Fatal("refusal not reported")
	}
}
