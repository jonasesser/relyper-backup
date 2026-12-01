// Relyper-owned: consistent copies of SQLite databases that apps keep in
// their volumes (Actual, Vaultwarden, …). Relyper Backup reads the volumes
// read-only; the sqlite3 tool copies a database with VACUUM INTO inside one
// read transaction, so the copy is consistent even while the app writes
// (also in WAL mode), and checks the copy with integrity_check.
package dbdump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// SQLiteTool is the sqlite3 command line tool (package "sqlite" in the
// image).
var SQLiteTool = "sqlite3"

// SQLiteDB is one SQLite database file in the data of a service.
type SQLiteDB struct {
	Service string
	// Rel is the path relative to the data (volume or bind mount).
	Rel string
	// Path is where Relyper Backup reads it; HostPath where it is on the
	// Docker host (for the restore script).
	Path     string
	HostPath string
	// Volume names the volume (or host directory) holding it.
	Volume string
}

// SQLiteDatabases lists the SQLite databases found in the app's data.
func SQLiteDatabases(app *discovery.App) []SQLiteDB {
	var out []SQLiteDB
	for _, s := range app.Services {
		out = append(out, ServiceSQLite(s)...)
	}
	return out
}

// ServiceSQLite lists the SQLite databases found in one service's data.
func ServiceSQLite(s discovery.Service) []SQLiteDB {
	var out []SQLiteDB
	for _, d := range s.Data {
		if d.BackupPath == "" || d.DatabaseFiles || d.Class == discovery.ClassSource {
			continue
		}
		vol := d.Name
		if vol == "" {
			vol = d.HostPath
		}
		for _, rel := range d.SQLite {
			out = append(out, SQLiteDB{Service: s.Name, Rel: rel, Path: filepath.Join(d.BackupPath, rel), HostPath: filepath.Join(d.HostPath, rel), Volume: vol})
		}
	}
	return out
}

// SQLiteSize is the size of a database file with its write-ahead log.
func SQLiteSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return -1
	}
	n := fi.Size()
	if w, err := os.Stat(path + "-wal"); err == nil {
		n += w.Size()
	}
	return n
}

var sqlitePathRe = regexp.MustCompile(`^/[A-Za-z0-9_.@+/-]{1,1000}$`)

// ValidSQLitePath reports whether an SQLite database path can be named in a
// database plan (absolute, no "..", no characters a shell or URI treats
// specially).
func ValidSQLitePath(p string) bool {
	return sqlitePathRe.MatchString(p) && !strings.Contains("/"+p+"/", "/../") && filepath.Clean(p) == p
}

// sqliteURI opens path read-only, also on a read-only mount.
func sqliteURI(path string) string {
	r := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")
	return "file:" + r.Replace(path) + "?mode=ro"
}

func runSQLite(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, SQLiteTool, args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &out, max: 1 << 20}
	cmd.Stderr = &limitedBuffer{buf: &errb, max: 4096}
	// No user configuration (~/.sqliterc) and no input.
	cmd.Stdin = nil
	cmd.Env = []string{"HOME=/nonexistent", "PATH=" + os.Getenv("PATH")}
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("the sqlite3 tool is not installed (it is part of the Relyper Backup image)")
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errors.New(firstLine(msg))
	}
	return out.String(), nil
}

// checkSQLite runs integrity_check on a copy and returns its table count.
func checkSQLite(ctx context.Context, path string) (int64, error) {
	out, err := runSQLite(ctx, "-batch", "-bail", "-noheader", "-list", "file:"+strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)+"?mode=ro",
		"PRAGMA integrity_check;", "SELECT count(*) FROM sqlite_schema WHERE type = 'table';")
	if err != nil {
		return 0, err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "ok" {
		return 0, fmt.Errorf("integrity check failed: %s", firstLine(out))
	}
	n, err := strconv.ParseInt(strings.TrimSpace(lines[len(lines)-1]), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unexpected output %q", firstLine(out))
	}
	return n, nil
}

// SQLiteTables returns the number of tables of a live database (read-only).
func SQLiteTables(ctx context.Context, path string) (int64, error) {
	out, err := runSQLite(ctx, "-batch", "-bail", "-noheader", "-list", "-cmd", ".timeout 5000", sqliteURI(path),
		"SELECT count(*) FROM sqlite_schema WHERE type = 'table';")
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(out), 10, 64)
}

// sqliteFileName is the dump file of a database: service and relative path
// in one name.
func sqliteFileName(service, rel string) string {
	ext := filepath.Ext(rel)
	if ext == "" || ext == "." {
		ext = ".sqlite"
	}
	base := strings.TrimSuffix(rel, filepath.Ext(rel))
	return filepath.Join("sqlite", fileName(service+"-"+strings.ReplaceAll(base, "/", "_"), ext[1:]))
}

// dumpSQLite copies one database consistently into dir and checks the copy.
func dumpSQLite(ctx context.Context, db SQLiteDB, label, dir string, log io.Writer) (*Dump, error) {
	start := time.Now()
	d := &Dump{Service: label, Engine: discovery.EngineSQLite, File: sqliteFileName(label, db.Rel), Database: db.Rel, Path: db.HostPath}
	dst := filepath.Join(dir, d.File)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return nil, err
	}
	if strings.ContainsAny(dst, "'\n") {
		return nil, errors.New("the dump directory contains characters that are not allowed")
	}
	_ = os.Remove(dst)
	fmt.Fprintf(log, "copying SQLite database %s of %s\n", db.Rel, label)
	// VACUUM INTO writes a compact copy from one read transaction: it is
	// consistent while the app keeps writing (the online backup restarts on
	// every write and may never finish) and has no WAL of its own. .timeout
	// waits while the app holds a lock.
	if _, err := runSQLite(ctx, "-batch", "-bail", "-cmd", ".timeout 30000", sqliteURI(db.Path), "VACUUM INTO '"+dst+"';"); err != nil {
		return nil, fmt.Errorf("copying %s: %w", db.Rel, err)
	}
	tables, err := checkSQLite(ctx, dst)
	if err != nil {
		return nil, fmt.Errorf("checking the copy of %s: %w", db.Rel, err)
	}
	sum, err := fileSHA256(dst)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(dst)
	if err != nil {
		return nil, err
	}
	d.Bytes, d.SHA256 = fi.Size(), sum
	d.Stats = map[string]int64{db.Rel: tables}
	d.Duration = time.Since(start).Round(time.Millisecond).String()
	fmt.Fprintf(log, "copied %s of %s: %d bytes, %d tables, integrity ok\n", db.Rel, label, d.Bytes, tables)
	return d, nil
}

// verifySQLite checks a copy restored from a snapshot: checksum, SQLite's
// integrity check and the table count recorded at dump time.
func verifySQLite(ctx context.Context, d Dump, path string, p Progress) *VerifyResult {
	start := time.Now()
	r := &VerifyResult{Service: d.Service, Database: d.Database, Engine: d.Engine, Image: d.Image, Expected: d.Stats, Restored: map[string]int64{}}
	if d.SHA256 != "" {
		p.Stage("Checking the checksum of the copy against the manifest")
		if sum, err := fileSHA256(path); err != nil || sum != d.SHA256 {
			r.Problems = append(r.Problems, "checksum of the copy does not match the manifest")
			p.Problem("checksum does not match")
		}
	}
	if len(r.Problems) == 0 {
		p.Stage("Opening the SQLite copy in a temporary folder, checking its integrity and counting rows")
		n, err := checkSQLite(ctx, path)
		if err != nil {
			r.Problems = append(r.Problems, firstLine(err.Error()))
		} else {
			r.Restored[d.Database] = n
			r.Problems = append(r.Problems, compareStats(d.Stats, r.Restored)...)
		}
		if len(r.Problems) > 0 {
			p.Problem(strings.Join(r.Problems, "; "))
		}
	}
	r.OK = len(r.Problems) == 0
	r.Duration = time.Since(start).Round(time.Millisecond).String()
	return r
}
