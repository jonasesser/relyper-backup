// Relyper-owned: record where Git checkouts in bind mounts come from
// (relyper #105). Data that is a Git clone can be left out of the backup
// and cloned again; the list in the recovery folder says from where, which
// branch and which commit.
package infra

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// GitSource is one Git checkout found below a bind mount.
type GitSource struct {
	// Path as Relyper Backup sees it, and HostPath on the Docker host.
	Path     string `json:"path"`
	HostPath string `json:"host_path,omitempty"`
	// Remotes maps remote names to their URLs, without user names,
	// passwords or tokens.
	Remotes map[string]string `json:"remotes,omitempty"`
	Branch  string            `json:"branch,omitempty"`
	Commit  string            `json:"commit,omitempty"`
	// Apps using the bind mount.
	Apps []string `json:"apps,omitempty"`
}

// GitSourcesName is the file in InventoryDir.
const GitSourcesName = "git-sources.json"

const (
	gitScanDepth = 4
	gitScanTime  = 20 * time.Second
)

var errGitScanStop = errors.New("stop")

// findGitSources looks for Git checkouts up to gitScanDepth levels below
// each root. It does not descend into a checkout once found.
func findGitSources(ctx context.Context, roots []string, limit time.Duration) []GitSource {
	stop := time.Now().Add(limit)
	var out []GitSource
	seen := map[string]bool{}
	for _, root := range roots {
		root = filepath.Clean(root)
		base := strings.Count(root, string(filepath.Separator))
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if ctx.Err() != nil || time.Now().After(stop) {
				return errGitScanStop
			}
			if !d.IsDir() {
				return nil
			}
			if strings.Count(p, string(filepath.Separator))-base > gitScanDepth {
				return fs.SkipDir
			}
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return fs.SkipDir
			}
			gitDir := filepath.Join(p, ".git")
			if fi, err := os.Stat(gitDir); err == nil && fi.IsDir() {
				if !seen[p] {
					seen[p] = true
					out = append(out, readGitSource(p, gitDir))
				}
				return fs.SkipDir
			}
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

var remoteRe = regexp.MustCompile(`^\[remote "([^"]+)"\]$`)

// readGitSource reads remotes, branch and commit from a .git directory.
func readGitSource(path, gitDir string) GitSource {
	src := GitSource{Path: path}
	if f, err := os.Open(filepath.Join(gitDir, "config")); err == nil {
		sc := bufio.NewScanner(f)
		remote := ""
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "[") {
				remote = ""
				if m := remoteRe.FindStringSubmatch(line); m != nil {
					remote = m[1]
				}
				continue
			}
			if remote == "" {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if ok && strings.TrimSpace(k) == "url" {
				if src.Remotes == nil {
					src.Remotes = map[string]string{}
				}
				src.Remotes[remote] = redactURL(strings.TrimSpace(v))
			}
		}
		f.Close()
	}
	head, _ := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	h := strings.TrimSpace(string(head))
	if ref, ok := strings.CutPrefix(h, "ref: "); ok {
		src.Branch = strings.TrimPrefix(ref, "refs/heads/")
		if b, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(ref))); err == nil {
			src.Commit = strings.TrimSpace(string(b))
		} else if b, err := os.ReadFile(filepath.Join(gitDir, "packed-refs")); err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				if sha, name, ok := strings.Cut(strings.TrimSpace(l), " "); ok && name == ref {
					src.Commit = sha
				}
			}
		}
	} else if len(h) == 40 || len(h) == 64 {
		src.Commit = h // detached HEAD
	}
	return src
}

// redactURL removes user names, passwords and tokens from a remote URL.
func redactURL(u string) string {
	if p, err := url.Parse(u); err == nil && p.Scheme != "" && p.Host != "" {
		p.User = nil
		return p.String()
	}
	// scp-like git@host:path: the user part is not a secret, keep it.
	return u
}

// gitSourceRoots are the bind mounts of all apps that Relyper Backup can
// read, with the apps that use them.
func gitSourceRoots(inv *discovery.Inventory) (roots []string, hostPaths map[string]string, apps map[string][]string) {
	hostPaths, apps = map[string]string{}, map[string][]string{}
	for _, a := range inv.Apps {
		for _, svc := range a.Services {
			for _, d := range svc.Data {
				if d.Type != "bind" || d.BackupPath == "" || d.BackupPath == "/" {
					continue
				}
				if _, ok := hostPaths[d.BackupPath]; !ok {
					roots = append(roots, d.BackupPath)
					hostPaths[d.BackupPath] = d.HostPath
				}
				if n := len(apps[d.BackupPath]); n == 0 || apps[d.BackupPath][n-1] != a.Name {
					apps[d.BackupPath] = append(apps[d.BackupPath], a.Name)
				}
			}
		}
	}
	sort.Strings(roots)
	return roots, hostPaths, apps
}

// writeGitSources writes GitSourcesName into dir.
func writeGitSources(ctx context.Context, inv *discovery.Inventory, dir string) error {
	roots, hostPaths, apps := gitSourceRoots(inv)
	srcs := findGitSources(ctx, roots, gitScanTime)
	for i := range srcs {
		for _, r := range roots {
			if srcs[i].Path == r || strings.HasPrefix(srcs[i].Path, r+"/") {
				srcs[i].HostPath = hostPaths[r] + strings.TrimPrefix(srcs[i].Path, r)
				srcs[i].Apps = apps[r]
				break
			}
		}
	}
	if srcs == nil {
		srcs = []GitSource{}
	}
	b, err := json.MarshalIndent(srcs, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, GitSourcesName), b)
}
