package dbdump

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

func needSQLite(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath(SQLiteTool); err != nil {
		t.Skip("sqlite3 not installed")
	}
}

// sqliteApp is an app whose volume holds two SQLite databases, one in WAL
// mode with an open write-ahead log.
func sqliteApp(t *testing.T) (*discovery.App, string) {
	t.Helper()
	vol := t.TempDir()
	for _, rel := range []string{"server-files/account.sqlite", "user-files/group-1.sqlite"} {
		p := filepath.Join(vol, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(SQLiteTool, p, "PRAGMA journal_mode=WAL;", "CREATE TABLE a(x); CREATE TABLE b(y); INSERT INTO a VALUES (1),(2),(3);").CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	app := &discovery.App{ID: "easypanel:hosting_budget", Name: "budget", Services: []discovery.Service{{
		Name: "budget", State: "running",
		Data: []discovery.Data{{Type: "volume", Name: "hosting_budget_data", HostPath: "/var/lib/docker/volumes/hosting_budget_data/_data", BackupPath: vol, Class: "persistent",
			SQLite: []string{"server-files/account.sqlite", "user-files/group-1.sqlite"}}},
	}}}
	return app, vol
}

func TestDumpAppSQLite(t *testing.T) {
	needSQLite(t)
	app, _ := sqliteApp(t)
	base := t.TempDir()
	m, err := DumpApp(context.Background(), nil, app, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Dumps) != 2 {
		t.Fatalf("dumps = %+v", m.Dumps)
	}
	d := m.Dumps[0]
	if d.Engine != discovery.EngineSQLite || d.Database != "server-files/account.sqlite" || d.Stats[d.Database] != 2 ||
		d.Path != "/var/lib/docker/volumes/hosting_budget_data/_data/server-files/account.sqlite" || d.SHA256 == "" {
		t.Fatalf("dump = %+v", d)
	}
	dir := Dir(base, app.ID)
	copyPath := filepath.Join(dir, d.File)
	if _, err := os.Stat(copyPath + "-wal"); err == nil {
		t.Fatal("the copy has a WAL file")
	}
	if r := verifySQLite(context.Background(), d, copyPath, noProgress{}); !r.OK {
		t.Fatalf("verify: %+v", r)
	}
	// A damaged copy fails the restore test.
	bad := filepath.Join(t.TempDir(), "bad.sqlite")
	b, _ := os.ReadFile(copyPath)
	b[len(b)-10] ^= 0xff
	_ = os.WriteFile(bad, b, 0o600)
	if r := verifySQLite(context.Background(), d, bad, noProgress{}); r.OK {
		t.Fatal("damaged copy verified")
	}

	// The restore script copies a database back (here to a mapped path).
	script, err := os.ReadFile(filepath.Join(dir, RestoreScriptName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "SQLite server-files/account.sqlite") {
		t.Fatalf("script without SQLite step:\n%s", script)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		// The script insists on docker for the server dumps; fake it.
		bin := t.TempDir()
		_ = os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	target := filepath.Join(t.TempDir(), "account.sqlite")
	_ = os.WriteFile(target+"-wal", []byte("stale"), 0o600)
	out, err := exec.Command("sh", filepath.Join(dir, RestoreScriptName), "--yes", "--database=budget/server-files/account.sqlite", "budget/server-files/account.sqlite="+target).CombinedOutput()
	if err != nil {
		t.Fatalf("restore: %v: %s", err, out)
	}
	if _, err := os.Stat(target + "-wal"); err == nil {
		t.Fatal("stale WAL left next to the restored database")
	}
	if n, err := SQLiteTables(context.Background(), target); err != nil || n != 2 {
		t.Fatalf("restored database: %d tables, %v (%s)", n, err, out)
	}
}

func TestDumpSetSQLite(t *testing.T) {
	needSQLite(t)
	app, vol := sqliteApp(t)
	inv := &discovery.Inventory{Apps: []discovery.App{*app}}
	base := t.TempDir()
	one := filepath.Join(vol, "user-files/group-1.sqlite")
	m, err := DumpSet(context.Background(), nil, inv, "dbset:budget", []Selection{{App: app.ID, Service: "budget", Database: one}}, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Dumps) != 1 || m.Dumps[0].Database != "user-files/group-1.sqlite" || len(m.Unselected) != 1 {
		t.Fatalf("manifest = %+v", m)
	}
	if _, err := DumpSet(context.Background(), nil, inv, "dbset:budget", []Selection{{App: app.ID, Service: "budget", Database: filepath.Join(vol, "gone.sqlite")}}, base, nil); err == nil {
		t.Fatal("missing database dumped")
	}
	m, err = DumpSet(context.Background(), nil, inv, "dbset:budget", []Selection{{App: app.ID, Service: "budget", Database: AllDatabases}}, base, nil)
	if err != nil || len(m.Dumps) != 2 {
		t.Fatalf("all: %+v %v", m, err)
	}
	// All except one; a database added later is in the next dump.
	newer := filepath.Join(vol, "user-files/group-2.sqlite")
	if out, err := exec.Command(SQLiteTool, newer, "CREATE TABLE c(z);").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	app.Services[0].Data[0].SQLite = append(app.Services[0].Data[0].SQLite, "user-files/group-2.sqlite")
	inv = &discovery.Inventory{Apps: []discovery.App{*app}}
	m, err = DumpSet(context.Background(), nil, inv, "dbset:budget", []Selection{{App: app.ID, Service: "budget", Database: AllDatabases}, {App: app.ID, Service: "budget", Database: ExcludePrefix + one}}, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range m.Dumps {
		got = append(got, d.Database)
	}
	if strings.Join(got, ",") != "server-files/account.sqlite,user-files/group-2.sqlite" || len(m.Unselected) != 1 {
		t.Fatalf("all except one: %v, unselected %v", got, m.Unselected)
	}
	// An exclusion needs "all".
	if _, err := DumpSet(context.Background(), nil, inv, "dbset:budget", []Selection{{App: app.ID, Service: "budget", Database: ExcludePrefix + one}}, base, nil); err == nil {
		t.Fatal("exclusion without all accepted")
	}
	dbs := []string{AllDatabases, ExcludePrefix + "legacy"}
	if !Covers(dbs, "shop") || Covers(dbs, "legacy") || WholeServer(dbs) || !WholeServer([]string{AllDatabases}) || Covers([]string{"a"}, "b") {
		t.Fatal("Covers/WholeServer")
	}
}

func TestValidSQLitePath(t *testing.T) {
	for p, want := range map[string]bool{
		"/var/lib/docker/volumes/x/_data/server-files/account.sqlite": true,
		"/a/b c.sqlite":   false,
		"/a/../b.sqlite":  false,
		"relative.sqlite": false,
		"/a/it's.sqlite":  false,
		"/a/b.sqlite?x=1": false,
		"/a//b.sqlite":    false,
	} {
		if got := ValidSQLitePath(p); got != want {
			t.Errorf("ValidSQLitePath(%q) = %v", p, got)
		}
		if want {
			if _, err := ParseSelection("compose:a|svc|" + p); err != nil {
				t.Errorf("selection with %q: %v", p, err)
			}
		}
	}
}
