package dbdump

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/docker"
)

// ManifestName is written next to the dumps of an app and backed up with
// them. It holds no secrets.
const ManifestName = "relyper-dumps.json"

// Manifest describes the dumps of one app.
type Manifest struct {
	App       string    `json:"app"`
	CreatedAt time.Time `json:"created_at"`
	Dumps     []Dump    `json:"dumps"`
	// Stopped lists database services of a stopped Swarm service (scaled
	// to 0). They are not dumped; their files are backed up as files,
	// which is consistent while the database does not run.
	Stopped []string `json:"stopped,omitempty"`
	// Selection is the chosen databases of a database plan (DumpSet), as
	// "app|service|database"; empty for the dumps of a whole app.
	Selection []string `json:"selection,omitempty"`
	// Unselected are the other databases found on the servers of the
	// selection ("app|service|database"), which this plan does not dump.
	Unselected []string `json:"unselected,omitempty"`
}

// Dump is one database dump.
type Dump struct {
	Service   string           `json:"service"`
	Engine    string           `json:"engine"`
	Image     string           `json:"image"`
	Container string           `json:"container"`
	File      string           `json:"file"`
	Bytes     int64            `json:"bytes"`
	SHA256    string           `json:"sha256"`
	User      string           `json:"user,omitempty"` // database superuser name (PostgreSQL), not secret
	Stats     map[string]int64 `json:"stats"`          // databases and their table/collection/key counts
	Duration  string           `json:"duration"`
	// Database is set when the dump holds only this database of the
	// server (a database plan that chose single databases).
	Database string `json:"database,omitempty"`
	// Users of that database; RolesFile holds them with their password
	// hashes and rights (PostgreSQL, MySQL/MariaDB; MongoDB keeps them in
	// the dump itself).
	Users       []string `json:"users,omitempty"`
	RolesFile   string   `json:"roles_file,omitempty"`
	RolesSHA256 string   `json:"roles_sha256,omitempty"`
	// Databases are extra dumps of each database on its own, for restoring
	// one database of a shared instance without touching the others. Only
	// made when the instance holds more than one database.
	Databases []DatabaseDump `json:"databases,omitempty"`
	// Path is where an SQLite database lives on the Docker host (engine
	// sqlite; Database is its path inside the volume).
	Path string `json:"path,omitempty"`
}

// DatabaseDump is the dump of one database of an instance.
type DatabaseDump struct {
	Name   string `json:"name"`
	File   string `json:"file"` // relative to the dump directory
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	// Users and RolesFile as in Dump.
	Users       []string `json:"users,omitempty"`
	RolesFile   string   `json:"roles_file,omitempty"`
	RolesSHA256 string   `json:"roles_sha256,omitempty"`
}

// Dir is the dump directory of an app.
func Dir(base, appID string) string {
	return filepath.Join(base, discovery.Slug(appID))
}

// DumpApp dumps every database of the app into Dir(base, appID) and writes
// the manifest. Earlier dumps of the app are replaced only when all dumps
// succeeded.
func DumpApp(ctx context.Context, c *docker.Client, app *discovery.App, base string, log io.Writer) (*Manifest, error) {
	if log == nil {
		log = io.Discard
	}
	dir := Dir(base, app.ID)
	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	m := &Manifest{App: app.ID, CreatedAt: time.Now().UTC()}
	for _, s := range app.Services {
		if s.Database == nil {
			continue
		}
		if s.State == "stopped" {
			fmt.Fprintf(log, "%s: stopped Swarm service, no dump; its files are backed up as files\n", s.Name)
			m.Stopped = append(m.Stopped, s.Name)
			continue
		}
		if s.State != "running" || s.ContainerID == "" {
			return nil, fmt.Errorf("%s: database container is not running on this host (%s)", s.Name, s.State)
		}
		d, err := dumpOne(ctx, c, s, tmp, log)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		m.Dumps = append(m.Dumps, *d)
	}
	// relyper: SQLite databases in the app's volumes.
	for _, db := range SQLiteDatabases(app) {
		d, err := dumpSQLite(ctx, db, db.Service, tmp, log)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", db.Service, err)
		}
		m.Dumps = append(m.Dumps, *d)
	}
	if len(m.Dumps) == 0 && len(m.Stopped) == 0 {
		return nil, errors.New("the app has no database")
	}
	return m, commit(m, dir, tmp)
}

// commit writes the manifest, restore script and notes into tmp and
// replaces dir with it.
func commit(m *Manifest, dir, tmp string) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(tmp, ManifestName), b, 0o600); err != nil {
		return err
	}
	// The snapshot explains itself: notes and a restore script that work
	// without Relyper Backup.
	if err := os.WriteFile(filepath.Join(tmp, RestoreScriptName), []byte(RestoreScript(m)), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, RestoreNotesName), []byte(RestoreNotes(m)), 0o600); err != nil {
		return err
	}
	old := dir + ".old"
	_ = os.RemoveAll(old)
	if _, err := os.Stat(dir); err == nil {
		if err := os.Rename(dir, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

func fileName(service, ext string) string {
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, service)
	return safe + "." + ext
}

func dumpOne(ctx context.Context, c *docker.Client, s discovery.Service, dir string, log io.Writer) (*Dump, error) {
	e, ok := engines[s.Database.Engine]
	if !ok {
		return nil, fmt.Errorf("no dump support for %s", s.Database.Engine)
	}
	start := time.Now()
	fmt.Fprintf(log, "dumping %s (%s, container %s)\n", s.Name, s.Database.Engine, s.Container)
	// Counts first: they describe what the dump must contain.
	stats, err := runCapture(ctx, c, s.ContainerID, e.stats)
	if err != nil {
		return nil, fmt.Errorf("reading database statistics: %w", err)
	}
	d := &Dump{Service: s.Name, Engine: s.Database.Engine, Image: s.Image, Container: s.Container, File: fileName(s.Name, e.ext), Stats: parseStats(stats)}
	if s.Database.Engine == discovery.EnginePostgres {
		if u, err := runCapture(ctx, c, s.ContainerID, pgUserPrint); err == nil {
			d.User = strings.TrimSpace(u)
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, d.File), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(f, h)}
	var stderr bytes.Buffer
	res, err := c.Exec(ctx, s.ContainerID, []string{"sh", "-c", e.dump}, nil, "", cw, &limitedBuffer{buf: &stderr, max: 4096})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("dump exited with %d: %s", res.ExitCode, strings.TrimSpace(stderr.String()))
	}
	if cw.n == 0 {
		return nil, errors.New("dump is empty")
	}
	d.Bytes, d.SHA256 = cw.n, hex.EncodeToString(h.Sum(nil))
	fmt.Fprintf(log, "dumped %s: %d bytes, sha256 %s, %d databases\n", s.Name, d.Bytes, d.SHA256[:12], len(d.Stats))
	if err := dumpDatabases(ctx, c, s, e, d, dir, log); err != nil {
		return nil, err
	}
	d.Duration = time.Since(start).Round(time.Millisecond).String()
	return d, nil
}

// dumpDatabases dumps every database of a shared instance on its own, next
// to the dump of the whole instance.
func dumpDatabases(ctx context.Context, c *docker.Client, s discovery.Service, e engine, d *Dump, dir string, log io.Writer) error {
	if e.dumpDB == "" {
		return nil
	}
	var names []string
	for n := range d.Stats {
		if slices.Contains(e.skipDB, n) {
			continue
		}
		if !ValidDatabaseName(n) {
			fmt.Fprintf(log, "%s: database %q has characters that cannot be dumped on its own; it is in the dump of the whole server\n", s.Name, n)
			continue
		}
		names = append(names, n)
	}
	if len(names) < 2 {
		return nil // one database: the instance dump is that database
	}
	sort.Strings(names)
	users := readUsers(ctx, c, s.ContainerID, e)
	sub := filepath.Join("databases", fileName(s.Name, "d"))
	if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
		return err
	}
	used := map[string]bool{}
	for _, n := range names {
		file := fileName(n, e.ext)
		for i := 2; used[file]; i++ {
			file = fileName(fmt.Sprintf("%s_%d", n, i), e.ext)
		}
		used[file] = true
		rel := filepath.Join(sub, file)
		n2, sum, err := dumpSingle(ctx, c, s.ContainerID, e, n, filepath.Join(dir, rel))
		if err != nil {
			return fmt.Errorf("dumping database %s on its own: %w", n, err)
		}
		dd := DatabaseDump{Name: n, File: rel, Bytes: n2, SHA256: sum}
		dd.Users = users[n]
		dd.RolesFile, dd.RolesSHA256 = dumpRoles(ctx, c, s.ContainerID, e, n, dir, rel+".roles.sql", log)
		d.Databases = append(d.Databases, dd)
	}
	fmt.Fprintf(log, "dumped %d databases of %s on their own\n", len(d.Databases), s.Name)
	return nil
}

// dumpSingle writes the dump of one database of a server to path.
func dumpSingle(ctx context.Context, c *docker.Client, container string, e engine, name, path string) (int64, string, error) {
	if !ValidDatabaseName(name) {
		return 0, "", fmt.Errorf("database name %q cannot be dumped on its own", name)
	}
	return execToFile(ctx, c, container, e.dumpDB, name, path)
}

// dumpRoles writes the users of one database with their password hashes
// and rights to dir/rel. It returns the file and its checksum, or "" when
// the engine keeps them in the dump or they cannot be read (e.g. the
// container's user may not read password hashes); the dump stays valid
// without them.
func dumpRoles(ctx context.Context, c *docker.Client, container string, e engine, name, dir, rel string, log io.Writer) (string, string) {
	if e.rolesDB == "" {
		return "", ""
	}
	n, sum, err := execToFile(ctx, c, container, e.rolesDB, name, filepath.Join(dir, rel))
	if err != nil || n == 0 {
		_ = os.Remove(filepath.Join(dir, rel))
		if err != nil {
			fmt.Fprintf(log, "users of database %s not saved: %s\n", name, firstLine(err.Error()))
		}
		return "", ""
	}
	return rel, sum
}

// readUsers returns the users with access to each database; empty when
// they cannot be read.
func readUsers(ctx context.Context, c *docker.Client, container string, e engine) map[string][]string {
	out := map[string][]string{}
	if e.users == "" {
		return out
	}
	s, err := runCapture(ctx, c, container, e.users)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(s, "\n") {
		db, u, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok && u != "" && !slices.Contains(out[db], u) {
			out[db] = append(out[db], u)
		}
	}
	return out
}

// execToFile runs a per-database script (database name in DatabaseEnv) and
// writes its output to path.
func execToFile(ctx context.Context, c *docker.Client, container, script, name, path string) (int64, string, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(f, h)}
	var stderr bytes.Buffer
	// The name goes in as an environment variable, never into the shell
	// script.
	res, err := c.Exec(ctx, container, []string{"sh", "-c", script}, []string{DatabaseEnv + "=" + name}, "", cw, &limitedBuffer{buf: &stderr, max: 4096})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && res.ExitCode != 0 {
		err = fmt.Errorf("exit %d: %s", res.ExitCode, strings.TrimSpace(stderr.String()))
	}
	if err == nil && cw.n == 0 {
		err = errors.New("dump is empty")
	}
	if err != nil {
		return 0, "", err
	}
	return cw.n, hex.EncodeToString(h.Sum(nil)), nil
}

func runCapture(ctx context.Context, c *docker.Client, container, script string) (string, error) {
	var out, errb bytes.Buffer
	res, err := c.Exec(ctx, container, []string{"sh", "-c", script}, nil, "", &limitedBuffer{buf: &out, max: 1 << 20}, &limitedBuffer{buf: &errb, max: 4096})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return out.String(), fmt.Errorf("exit %d: %s", res.ExitCode, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

// VerifyResult is the outcome of restoring one dump into a throwaway
// container.
type VerifyResult struct {
	Service  string           `json:"service"`
	Database string           `json:"database,omitempty"`
	Engine   string           `json:"engine"`
	Image    string           `json:"image"`
	OK       bool             `json:"ok"`
	Problems []string         `json:"problems,omitempty"`
	Expected map[string]int64 `json:"expected,omitempty"`
	Restored map[string]int64 `json:"restored,omitempty"`
	Duration string           `json:"duration"`
}

// Progress receives the stages of a verification so they can be shown
// while it runs. Stage starts a new stage (the previous one finished fine);
// Problem marks the current stage as failed.
type Progress interface {
	Stage(text string)
	Problem(text string)
}

type noProgress struct{}

func (noProgress) Stage(string)   {}
func (noProgress) Problem(string) {}

// LogProgress writes the stages of a verification as lines to w.
func LogProgress(w io.Writer) Progress { return logProgress{w} }

type logProgress struct{ w io.Writer }

func (l logProgress) Stage(text string)   { fmt.Fprintln(l.w, text) }
func (l logProgress) Problem(text string) { fmt.Fprintln(l.w, "  problem: "+text) }

// Verify restores a dump file into an isolated container (same image, no
// network, label relyper.verify=true), compares the content with the counts
// recorded at dump time and removes the container.
func Verify(ctx context.Context, c *docker.Client, d Dump, dumpPath string, p Progress) (*VerifyResult, error) {
	if p == nil {
		p = noProgress{}
	}
	if d.Engine == discovery.EngineSQLite {
		return verifySQLite(ctx, d, dumpPath, p), nil
	}
	e, ok := engines[d.Engine]
	if !ok {
		return nil, fmt.Errorf("no verification support for %s", d.Engine)
	}
	start := time.Now()
	r := &VerifyResult{Service: d.Service, Database: d.Database, Engine: d.Engine, Image: d.Image, Expected: d.Stats}
	fi, err := os.Stat(dumpPath)
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	if d.SHA256 != "" {
		p.Stage("Checking the checksum of the dump against the manifest")
		sum, err := fileSHA256(dumpPath)
		if err != nil {
			return nil, err
		}
		if sum != d.SHA256 {
			r.Problems = append(r.Problems, "checksum of the dump does not match the manifest")
			p.Problem("checksum does not match")
			r.Duration = time.Since(start).Round(time.Millisecond).String()
			return r, nil
		}
	}
	pw := randomHex(VerifyPasswordLen / 2)
	name := "relyper-verify-" + randomHex(6)
	p.Stage(fmt.Sprintf("Creating throwaway container %s from image %s (no network)", name, d.Image))
	id, err := c.CreateVerifyContainer(ctx, name, docker.ContainerConfig{Image: d.Image, Env: e.verifyEnv(pw, d.User)})
	if err != nil {
		return nil, fmt.Errorf("creating verification container from %s: %w", d.Image, err)
	}
	defer func() {
		p.Stage("Removing the throwaway container " + name)
		rmCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := c.RemoveVerifyContainer(rmCtx, id); err != nil {
			p.Problem("removing failed: " + firstLine(err.Error()))
		}
	}()
	restoreName := "dump." + e.ext
	if e.restoreBeforeStart != "" {
		restoreName = "dump.rdb"
		p.Stage("Copying the dump into the container")
		if err := c.PutArchive(ctx, id, e.restoreBeforeStart, tarOf(restoreName, dumpPath, size)); err != nil {
			return nil, fmt.Errorf("copying the dump: %w", err)
		}
	}
	p.Stage("Starting the container and waiting until the database is ready")
	if err := c.StartContainer(ctx, id); err != nil {
		return nil, fmt.Errorf("starting verification container: %w", err)
	}
	if err := waitReady(ctx, c, id, e.ready, pw, 3*time.Minute); err != nil {
		return nil, err
	}
	if e.restoreBeforeStart == "" {
		p.Stage("Copying the dump into the container")
		if _, err := runCapture(ctx, c, id, prepareRestoreDir); err != nil {
			return nil, err
		}
		if err := c.PutArchive(ctx, id, restoreDir, tarOf(restoreName, dumpPath, size)); err != nil {
			return nil, fmt.Errorf("copying the dump: %w", err)
		}
		p.Stage("Restoring the dump into the throwaway database")
		script, env := e.restore, verifyExecEnv(d.Engine, pw)
		if d.Database != "" && e.restoreDB != "" {
			script, env = e.restoreDB, append(env, DatabaseEnv+"="+d.Database)
		}
		if out, err := runCaptureEnv(ctx, c, id, script, env); err != nil {
			msg := "restore failed: " + firstLine(err.Error()+" "+out)
			r.Problems = append(r.Problems, msg)
			p.Problem(msg)
		}
	}
	p.Stage("Counting tables and rows in the restored database and comparing them with the dump")
	stats, err := runCaptureEnv(ctx, c, id, e.stats, verifyExecEnv(d.Engine, pw))
	var problems []string
	if err != nil {
		problems = append(problems, "reading restored content failed: "+firstLine(err.Error()))
	}
	r.Restored = parseStats(stats)
	problems = append(problems, compareStats(d.Stats, r.Restored)...)
	if len(problems) > 0 {
		p.Problem(strings.Join(problems, "; "))
	}
	r.Problems = append(r.Problems, problems...)
	r.OK = len(r.Problems) == 0
	r.Duration = time.Since(start).Round(time.Millisecond).String()
	return r, nil
}

// verifyExecEnv gives exec'd commands in the verification container the
// random password (the container env already has it; this keeps scripts
// uniform).
func verifyExecEnv(engine, pw string) []string {
	switch engine {
	case discovery.EnginePostgres:
		return []string{"POSTGRES_PASSWORD=" + pw}
	case discovery.EngineMySQL, discovery.EngineMariaDB:
		return []string{"MARIADB_ROOT_PASSWORD=" + pw}
	}
	return nil
}

func runCaptureEnv(ctx context.Context, c *docker.Client, container, script string, env []string) (string, error) {
	var out, errb bytes.Buffer
	res, err := c.Exec(ctx, container, []string{"sh", "-c", script}, env, "", &limitedBuffer{buf: &out, max: 1 << 20}, &limitedBuffer{buf: &errb, max: 4096})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return out.String(), fmt.Errorf("exit %d: %s", res.ExitCode, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func waitReady(ctx context.Context, c *docker.Client, id, script, pw string, max time.Duration) error {
	deadline := time.Now().Add(max)
	for {
		res, err := c.Exec(ctx, id, []string{"sh", "-c", script}, []string{"MARIADB_ROOT_PASSWORD=" + pw}, "", nil, nil)
		if err == nil && res.ExitCode == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("verification container did not become ready")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// tarOf streams a one-file tar archive of the file at path.
func tarOf(name, path string, size int64) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		f, err := os.Open(path)
		if err != nil {
			pw.CloseWithError(err)
			return
		}
		defer f.Close()
		tw := tar.NewWriter(pw)
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: size, ModTime: time.Now(), Uid: 999, Gid: 999}); err != nil {
			pw.CloseWithError(err)
			return
		}
		if _, err := io.CopyN(tw, f, size); err != nil {
			pw.CloseWithError(err)
			return
		}
		pw.CloseWithError(tw.Close())
	}()
	return pr
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
