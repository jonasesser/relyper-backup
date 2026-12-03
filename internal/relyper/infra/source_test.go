package infra

import (
	"strings"
	"testing"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

func TestSourceLines(t *testing.T) {
	git := &discovery.App{
		Git:      []discovery.GitSource{{Service: "budget", Path: "/etc/easypanel/projects/hosting/budget/code", URL: "https://github.com/acme/budget.git", Branch: "main", Commit: "0123456789abcdef0123456789abcdef01234567", CommitTime: "2026-11-30T10:00:00+01:00", Author: "Ada", Subject: "Fix `x`"}},
		Services: []discovery.Service{{Name: "budget", Image: "easypanel/hosting/budget:latest", ImageID: "sha256:aaaabbbbccccdddd", ImageCreated: "2026-12-01T08:00:00Z"}},
	}
	l := strings.Join(sourceLines(git.Source()), "\n")
	for _, want := range []string{"budget: Git `https://github.com/acme/budget.git`, branch `main`, commit `0123456789abcdef0123456789abcdef01234567` (2026-11-30, Ada, \"Fix 'x'\")", "built on this host by Easypanel", "image ID `aaaabbbbcccc`", "built 2026-12-01", "check out this commit"} {
		if !strings.Contains(l, want) {
			t.Errorf("missing %q in\n%s", want, l)
		}
	}
	img := &discovery.App{Services: []discovery.Service{{Name: "db", Image: "postgres:17", ImageDigest: "postgres@sha256:abc"}}}
	l = strings.Join(sourceLines(img.Source()), "\n")
	if !strings.Contains(l, "db: image `postgres:17`, digest `postgres@sha256:abc`") || !strings.Contains(l, "docker pull postgres@sha256:abc") {
		t.Errorf("image lines:\n%s", l)
	}
	up := &discovery.App{Services: []discovery.Service{{Name: "docs", Image: "easypanel/gp-infra/gp-docs:latest"}}}
	if l = strings.Join(sourceLines(up.Source()), "\n"); !strings.Contains(l, "without Git") {
		t.Errorf("built lines:\n%s", l)
	}
}
