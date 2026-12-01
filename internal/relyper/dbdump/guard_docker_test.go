//go:build docker

// Relyper-owned integration test: database plans through the Docker guard.
//
//	go test -tags docker -run Guard ./internal/relyper/dbdump/
package dbdump_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/docker"
	"github.com/garethgeorge/backrest/internal/relyper/dockerguard"
)

func sh(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func ready(t *testing.T, name, script string) {
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		if exec.Command("docker", "exec", name, "sh", "-c", script).Run() == nil {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("%s not ready", name)
}

func TestGuardDatabasePlan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	direct, err := docker.New(docker.EndpointFromEnv())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := direct.Ping(ctx); err != nil {
		t.Skip("no docker daemon:", err)
	}
	g, err := dockerguard.New(dockerguard.Config{Upstream: docker.EndpointFromEnv(), Dumps: true, Verify: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g)
	defer srv.Close()
	c, err := docker.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range [][]string{
		{"relyper-gt-pg", "postgres:16-alpine", "POSTGRES_PASSWORD=pg-secret-123", "POSTGRES_USER=app", "POSTGRES_DB=shop"},
		{"relyper-gt-mongo", "mongo:7", "MONGO_INITDB_ROOT_USERNAME=root", "MONGO_INITDB_ROOT_PASSWORD=mongo-secret-012"},
	} {
		args := []string{"run", "-d", "--name", x[0], "--label", "com.docker.compose.project=relyper-gt", "--label", "com.docker.compose.service=" + strings.TrimPrefix(x[0], "relyper-gt-")}
		for _, e := range x[2:] {
			args = append(args, "-e", e)
		}
		sh(t, append(args, x[1])...)
		name := x[0]
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() })
	}
	ready(t, "relyper-gt-pg", `pg_isready -h 127.0.0.1 -U app`)
	sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "shop", "-c", "create table orders(id int primary key, item text); insert into orders select g, repeat('x', 200) from generate_series(1,2000) g; create table customers(id int);")
	sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "shop", "-c", "create user shopuser password 'shop-pw-1'; create table owned(id int); alter table owned owner to shopuser; grant select on orders to shopuser;")
	sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "postgres", "-c", "create database reports")
	sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "reports", "-c", "create table daily(d date)")
	ready(t, "relyper-gt-mongo", `mongosh --quiet -u root -p mongo-secret-012 --eval 'db.runCommand({ping:1}).ok'`)
	sh(t, "exec", "relyper-gt-mongo", "mongosh", "--quiet", "-u", "root", "-p", "mongo-secret-012", "--eval", `db.getSiblingDB("app").users.insertMany([{a:1},{a:2}]); db.getSiblingDB("app").createUser({user:"appuser",pwd:"app-pw-1",roles:[{role:"readWrite",db:"app"}]}); db.getSiblingDB("other").things.insertOne({y:1})`)

	ctrs, err := direct.ListContainers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	apps, _ := discovery.Build(ctrs, nil, discovery.Options{})
	inv := &discovery.Inventory{Apps: apps}
	app := inv.Find("compose:relyper-gt")
	if app == nil {
		t.Fatal("app not found")
	}
	// Databases and sizes, read through the guard.
	for _, s := range app.Services {
		info, err := dbdump.Inspect(ctx, c, s)
		if err != nil {
			t.Fatalf("inspect %s: %v", s.Name, err)
		}
		var names []string
		for _, d := range info.Databases {
			names = append(names, d.Name)
			if d.Bytes < 0 || !d.Single {
				t.Errorf("%s/%s: %+v", s.Name, d.Name, d)
			}
		}
		t.Logf("%s: %d bytes %+v", s.Name, info.Bytes, info.Databases)
		want := map[string][]string{"pg": {"reports", "shop"}, "mongo": {"app", "other"}}[s.Name]
		if !slices.Equal(names, want) || info.Bytes <= 0 {
			t.Fatalf("%s databases %v, want %v", s.Name, names, want)
		}
		// Users of the first chosen database (shop, app).
		db := map[string]string{"pg": "shop", "mongo": "app"}[s.Name]
		wantUsers := map[string][]string{"pg": {"app", "shopuser"}, "mongo": {"appuser"}}[s.Name]
		if i := slices.IndexFunc(info.Databases, func(d dbdump.DatabaseInfo) bool { return d.Name == db }); !slices.Equal(info.Databases[i].Users, wantUsers) {
			t.Fatalf("%s users %+v, want %v", s.Name, info.Databases, wantUsers)
		}
	}

	sel := []dbdump.Selection{{App: app.ID, Service: "pg", Database: "shop"}, {App: app.ID, Service: "mongo", Database: "app"}}
	base := t.TempDir()
	var log bytes.Buffer
	m, err := dbdump.DumpSet(ctx, c, inv, "dbset:main", sel, base, &log)
	if err != nil {
		t.Fatalf("dump set: %v\n%s", err, log.String())
	}
	if len(m.Dumps) != 2 || !slices.Equal(m.Unselected, []string{app.ID + "|mongo|other", app.ID + "|pg|reports"}) {
		t.Fatalf("manifest %+v", m)
	}
	dir := dbdump.Dir(base, "dbset:main")
	for _, d := range m.Dumps {
		if d.Database == "" || len(d.Stats) != 1 {
			t.Fatalf("dump %+v", d)
		}
		r, err := dbdump.Verify(ctx, c, d, filepath.Join(dir, d.File), dbdump.LogProgress(&log))
		if err != nil || !r.OK {
			t.Fatalf("verify %s/%s through the guard: %v %+v\n%s", d.Service, d.Database, err, r, log.String())
		}
	}
	if strings.Contains(log.String(), "secret") {
		t.Fatal("secret in log")
	}
	// The users of the single PostgreSQL database are saved with their hash.
	pgDump := m.Dumps[slices.IndexFunc(m.Dumps, func(d dbdump.Dump) bool { return d.Engine == discovery.EnginePostgres })]
	roles, err := os.ReadFile(filepath.Join(dir, pgDump.RolesFile))
	if pgDump.RolesFile == "" || err != nil || !strings.Contains(string(roles), "shopuser") || !strings.Contains(string(roles), "SCRAM-SHA-256") || strings.Contains(string(roles), "shop-pw-1") {
		t.Fatalf("roles file %q: %v\n%s", pgDump.RolesFile, err, roles)
	}
	// A database that disappeared fails the dump.
	if _, err := dbdump.DumpSet(ctx, c, inv, "dbset:main", []dbdump.Selection{{App: app.ID, Service: "pg", Database: "gone"}}, base, &log); err == nil {
		t.Fatal("dump of a missing database succeeded")
	}

	// The restore script loads only the chosen database.
	sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "shop", "-c", "drop table orders")
	sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "reports", "-c", "create table extra(x int)")
	out, err := exec.Command("sh", filepath.Join(dir, dbdump.RestoreScriptName), "--yes").CombinedOutput()
	if err != nil {
		t.Fatalf("restore script: %v\n%s", err, out)
	}
	if n := sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "shop", "-At", "-c", "select count(*) from orders"); n != "2000" {
		t.Fatalf("orders after restore: %q", n)
	}
	if n := sh(t, "exec", "relyper-gt-pg", "psql", "-U", "app", "-d", "reports", "-At", "-c", "select count(*) from information_schema.tables where table_name='extra'"); n != "1" {
		t.Fatalf("the unselected database was touched: %q", n)
	}

	// Into a fresh server: the user is created and logs in with its old
	// password; MongoDB brings its database user along in the dump.
	sh(t, "run", "-d", "--name", "relyper-gt-pg2", "-e", "POSTGRES_PASSWORD=other-123", "-e", "POSTGRES_USER=app", "postgres:16-alpine")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", "relyper-gt-pg2").Run() })
	ready(t, "relyper-gt-pg2", `pg_isready -h 127.0.0.1 -U app`)
	time.Sleep(2 * time.Second)
	sh(t, "exec", "relyper-gt-mongo", "mongosh", "--quiet", "-u", "root", "-p", "mongo-secret-012", "--eval", `db.getSiblingDB("app").dropUser("appuser")`)
	out, err = exec.Command("sh", filepath.Join(dir, dbdump.RestoreScriptName), "--yes", "relyper-gt.pg=relyper-gt-pg2").CombinedOutput()
	if err != nil {
		t.Fatalf("restore into a fresh server: %v\n%s", err, out)
	}
	if n := sh(t, "exec", "-e", "PGPASSWORD=shop-pw-1", "relyper-gt-pg2", "psql", "-h", "127.0.0.1", "-U", "shopuser", "-d", "shop", "-At", "-c", "select count(*) from orders"); n != "2000" {
		t.Fatalf("shopuser on the fresh server: %q", n)
	}
	if n := sh(t, "exec", "relyper-gt-mongo", "mongosh", "--quiet", "-u", "appuser", "-p", "app-pw-1", "--authenticationDatabase", "app", "--eval", `db.getSiblingDB("app").users.countDocuments()`); n != "2" {
		t.Fatalf("appuser after restore: %q", n)
	}

	// --service limits the script to one server; --database loads one
	// single-database dump.
	sh(t, "exec", "relyper-gt-pg2", "psql", "-U", "app", "-d", "shop", "-c", "drop table orders")
	out, err = exec.Command("sh", filepath.Join(dir, dbdump.RestoreScriptName), "--yes", "--service=relyper-gt.mongo", "relyper-gt.pg=relyper-gt-pg2").CombinedOutput()
	if err != nil || strings.Contains(string(out), "relyper-gt.pg/shop: loaded") {
		t.Fatalf("--service: %v\n%s", err, out)
	}
	out, err = exec.Command("sh", filepath.Join(dir, dbdump.RestoreScriptName), "--yes", "--database=relyper-gt.pg/shop", "relyper-gt.pg=relyper-gt-pg2").CombinedOutput()
	if err != nil {
		t.Fatalf("--database: %v\n%s", err, out)
	}
	if n := sh(t, "exec", "relyper-gt-pg2", "psql", "-U", "app", "-d", "shop", "-At", "-c", "select count(*) from orders"); n != "2000" {
		t.Fatalf("orders after --database: %q", n)
	}
}
