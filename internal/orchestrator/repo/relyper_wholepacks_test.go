// Relyper-owned test (relyper #115).
package repo

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
)

// localFetcher reads from a local repository directory like rclone would.
type localFetcher struct {
	root  string
	files []string // data files copied
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o600)
}

func (f *localFetcher) CopyDir(_ context.Context, remote, local string) error {
	entries, err := os.ReadDir(filepath.Join(f.root, remote))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(local, 0o700); err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			if err := copyFile(filepath.Join(f.root, remote, e.Name()), filepath.Join(local, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *localFetcher) CopyFile(_ context.Context, remote, local string) error {
	if strings.HasPrefix(remote, "data/") {
		f.files = append(f.files, remote)
	}
	return copyFile(filepath.Join(f.root, remote), local)
}

func (f *localFetcher) List(_ context.Context, remote string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(f.root, remote))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

func countPacks(t *testing.T, root string) int {
	n := 0
	filepath.WalkDir(filepath.Join(root, "data"), func(_ string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestDumpWholePacks(t *testing.T) {
	repoDir := t.TempDir()
	src := t.TempDir()
	want := make([]byte, 9<<20)
	rand.Read(want)
	other := make([]byte, 12<<20)
	rand.Read(other)
	if err := os.WriteFile(filepath.Join(src, "dump.sql"), want, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "other.bin"), other, 0o600); err != nil {
		t.Fatal(err)
	}
	r := initRepoHelper(t, configForTest, &v1.Repo{Id: "src", Uri: repoDir, Password: "test-password", Flags: []string{"--no-cache", "--pack-size=4"}})
	sum, err := r.Backup(context.Background(), &v1.Plan{Id: "p", Paths: []string{src}}, false, nil)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	total := countPacks(t, repoDir)

	f := &localFetcher{root: repoDir}
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	io.WriteString(out, "stale content from an earlier try that is longer than nothing")
	dump := func(ctx context.Context, uri string, w io.Writer) error {
		return r.repo.WithURI(uri).Dump(ctx, sum.SnapshotId, filepath.Join(src, "dump.sql"), w)
	}
	var steps []string
	if err := dumpWholePacks(context.Background(), dump, f, t.TempDir(), out, func(s string) { steps = append(steps, s) }); err != nil {
		t.Fatalf("dumpWholePacks: %v", err)
	}
	got, _ := os.ReadFile(out.Name())
	if !bytes.Equal(got, want) {
		t.Fatalf("dump differs: %d bytes, want %d", len(got), len(want))
	}
	if len(f.files) == 0 || len(f.files) >= total {
		t.Fatalf("downloaded %d of %d packs; want only the needed ones", len(f.files), total)
	}
	t.Logf("downloaded %d of %d packs in %d rounds", len(f.files), total, len(steps)+1)
}

func TestPrefersWholePacks(t *testing.T) {
	for _, tc := range []struct {
		uri    string
		env    []string
		prefer bool
		can    bool
	}{
		{"rclone:myftp:backups", []string{"RCLONE_CONFIG_MYFTP_TYPE=ftp"}, true, true},
		{"rclone:drive:x", []string{"RCLONE_CONFIG_DRIVE_TYPE=drive"}, false, true},
		{"sftp:u123456@backup.example.com:/r", nil, false, false},
		{"/data/repo", nil, false, false},
	} {
		r := &RepoOrchestrator{repoConfig: &v1.Repo{Uri: tc.uri, Env: tc.env}}
		if r.PrefersWholePacks() != tc.prefer || r.SupportsWholePacks() != tc.can {
			t.Errorf("%s: prefer=%v can=%v", tc.uri, r.PrefersWholePacks(), r.SupportsWholePacks())
		}
	}
}
