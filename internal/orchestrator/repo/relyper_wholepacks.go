// Relyper-owned: read a file from a snapshot after downloading the pack
// files it needs as whole files (relyper #115).
//
// Some FTP servers answer reads of a part of a file (a restore reads single
// blobs from the middle of a pack) with errors, although reading the whole
// file works: a full read-data check passes while restores keep failing with
// "Load(<data/…>) does not exist" or HTTP 500. For rclone repositories this
// copies config, keys, index and snapshots and then only the packs restic
// asks for, each as a whole file, into a local directory and runs restic
// dump against that copy. The repository on the server is only read.
package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// ErrWholePacksUnsupported is returned for repositories that are not
// reached through rclone.
var ErrWholePacksUnsupported = errors.New("whole-pack reads are only available for rclone repositories")

// maxWholePackRounds bounds how often restic is started again after
// missing packs were downloaded; every round downloads at least one pack.
const maxWholePackRounds = 400

var (
	rcloneRepoRe   = regexp.MustCompile(`^rclone:([^:]+):(.*)$`)
	missingPackRe  = regexp.MustCompile(`<data/([0-9a-f]{8,64})>|data/[0-9a-f]{2}/([0-9a-f]{64})`)
	fullPackNameRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// packFetcher copies files of the repository. remote paths are relative to
// the repository root ("keys", "data/ab/abcd…").
type packFetcher interface {
	// CopyDir copies the files of a directory (not recursive for "data").
	CopyDir(ctx context.Context, remote, local string) error
	// CopyFile copies one file.
	CopyFile(ctx context.Context, remote, local string) error
	// List returns the file names in a directory.
	List(ctx context.Context, remote string) ([]string, error)
}

// rcloneFetcher runs the rclone binary with the repository's environment
// (RCLONE_CONFIG_* and SSL_CERT_FILE). rclone copies whole files.
type rcloneFetcher struct {
	base string // "remote:path" without trailing slash
	env  []string
}

func (f *rcloneFetcher) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "rclone", args...)
	cmd.Env = f.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 2000 {
			msg = msg[len(msg)-2000:]
		}
		return out, fmt.Errorf("rclone %s: %w: %s", args[0], err, msg)
	}
	return out, nil
}

func (f *rcloneFetcher) remote(p string) string {
	if strings.HasSuffix(f.base, ":") {
		return f.base + p
	}
	return f.base + "/" + p
}

// Few parallel transfers: such servers often allow only a few sessions.
func (f *rcloneFetcher) CopyDir(ctx context.Context, remote, local string) error {
	_, err := f.run(ctx, "copy", "--check-first", "--transfers", "2", "--checkers", "2", "--retries", "3", f.remote(remote), local)
	return err
}

func (f *rcloneFetcher) CopyFile(ctx context.Context, remote, local string) error {
	_, err := f.run(ctx, "copyto", "--retries", "3", f.remote(remote), local)
	return err
}

func (f *rcloneFetcher) List(ctx context.Context, remote string) ([]string, error) {
	out, err := f.run(ctx, "lsf", "--files-only", f.remote(remote))
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// SupportsWholePacks reports whether DumpWholePacks works for this
// repository (rclone repositories).
func (r *RepoOrchestrator) SupportsWholePacks() bool {
	return rcloneRepoRe.MatchString(r.repoConfig.GetUri())
}

// PrefersWholePacks reports whether whole-pack reads should be the first
// choice: rclone repositories whose remote is FTP (relyper #116), where
// partial reads are known to fail on some servers.
func (r *RepoOrchestrator) PrefersWholePacks() bool {
	m := rcloneRepoRe.FindStringSubmatch(r.repoConfig.GetUri())
	if m == nil {
		return false
	}
	key := "RCLONE_CONFIG_" + strings.ToUpper(m[1]) + "_TYPE="
	for _, e := range r.repoConfig.GetEnv() {
		if strings.HasPrefix(e, key) && strings.EqualFold(strings.TrimSpace(e[len(key):]), "ftp") {
			return true
		}
	}
	return false
}

func (r *RepoOrchestrator) packFetcher() (*rcloneFetcher, error) {
	m := rcloneRepoRe.FindStringSubmatch(r.repoConfig.GetUri())
	if m == nil {
		return nil, ErrWholePacksUnsupported
	}
	env := os.Environ()
	for _, e := range r.repoConfig.GetEnv() {
		env = append(env, ExpandEnv(e))
	}
	return &rcloneFetcher{base: m[1] + ":" + strings.TrimRight(m[2], "/"), env: env}, nil
}

// DumpWholePacks writes snapshotPath of the snapshot to output like Dump,
// but reads the repository from a local copy in workDir that holds only the
// pack files the dump needs, each downloaded as a whole file. progress (may
// be nil) receives short status lines. workDir is left for the caller to
// remove.
func (r *RepoOrchestrator) DumpWholePacks(ctx context.Context, snapshotID, snapshotPath, workDir string, output io.WriteSeeker, progress func(string)) error {
	f, err := r.packFetcher()
	if err != nil {
		return err
	}
	ctx, flush := forwardResticLogs(ctx)
	defer flush()
	dump := func(ctx context.Context, uri string, out io.Writer) error {
		return r.repo.WithURI(uri).Dump(ctx, snapshotID, snapshotPath, out)
	}
	return dumpWholePacks(ctx, dump, f, workDir, output, progress)
}

// dumpFunc runs restic dump against the repository at uri.
type dumpFunc func(ctx context.Context, uri string, out io.Writer) error

func dumpWholePacks(ctx context.Context, dump dumpFunc, f packFetcher, workDir string, output io.WriteSeeker, progress func(string)) error {
	return wholePacks(ctx, f, workDir, progress, func(ctx context.Context, uri string) (string, error) {
		if _, err := output.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if t, ok := output.(interface{ Truncate(int64) error }); ok {
			if err := t.Truncate(0); err != nil {
				return "", err
			}
		}
		err := dump(ctx, uri, output)
		if err != nil {
			return err.Error(), err
		}
		return "", nil
	})
}

// runFunc runs restic against the local copy at uri and returns the text
// in which it reports missing packs.
type runFunc func(ctx context.Context, uri string) (string, error)

// errFatal marks an error of run that must not lead to another round.
type errFatal struct{ error }

// wholePacks copies config, keys, index and snapshots into workDir/repo and
// runs run against that copy; while restic reports pack files missing, it
// downloads them as whole files and runs again.
func wholePacks(ctx context.Context, f packFetcher, workDir string, progress func(string), run runFunc) error {
	if progress == nil {
		progress = func(string) {}
	}
	mirror := filepath.Join(workDir, "repo")
	if err := os.MkdirAll(filepath.Join(mirror, "data"), 0o700); err != nil {
		return err
	}
	progress("copying the repository index")
	if err := f.CopyFile(ctx, "config", filepath.Join(mirror, "config")); err != nil {
		return err
	}
	for _, dir := range []string{"keys", "index", "snapshots"} {
		if err := f.CopyDir(ctx, dir, filepath.Join(mirror, dir)); err != nil {
			return err
		}
	}
	fetched := map[string]bool{}
	listed := map[string][]string{}
	for round := 1; ; round++ {
		text, err := run(ctx, mirror)
		if err == nil || ctx.Err() != nil {
			return err
		}
		if fe, ok := err.(errFatal); ok {
			return fe.error
		}
		seen := map[string]bool{}
		var missing []string
		for _, mm := range missingPackRe.FindAllStringSubmatch(text, -1) {
			id := mm[1] + mm[2]
			if !seen[id] {
				seen[id] = true
				missing = append(missing, id)
			}
		}
		if len(missing) == 0 || round >= maxWholePackRounds {
			return err
		}
		added := 0
		for _, prefix := range missing {
			dir := path.Join("data", prefix[:2])
			names, ok := listed[dir]
			if !ok {
				var lerr error
				names, lerr = f.List(ctx, dir)
				if lerr != nil {
					return lerr
				}
				listed[dir] = names
			}
			var full string
			for _, n := range names {
				if fullPackNameRe.MatchString(n) && strings.HasPrefix(n, prefix) {
					if full != "" {
						return fmt.Errorf("pack prefix %s is not unique", prefix)
					}
					full = n
				}
			}
			if full == "" {
				return fmt.Errorf("pack %s is listed in the index but not on the storage: %w", prefix, err)
			}
			if fetched[full] {
				continue
			}
			if cerr := f.CopyFile(ctx, path.Join(dir, full), filepath.Join(mirror, "data", prefix[:2], full)); cerr != nil {
				return fmt.Errorf("downloading pack %s as a whole file failed: %w", full[:10], cerr)
			}
			fetched[full] = true
			added++
			progress(fmt.Sprintf("%d whole pack %s downloaded", len(fetched), map[bool]string{true: "file", false: "files"}[len(fetched) == 1]))
		}
		if added == 0 {
			// Every pack restic missed is here already: the failure is
			// something else (e.g. a damaged pack).
			return err
		}
	}
}
