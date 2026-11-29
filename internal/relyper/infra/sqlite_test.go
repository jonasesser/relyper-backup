package infra

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/config"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/oplog/sqlitestore"
	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// SQLite databases in an app's volume are listed like other databases: as
// items of the app, as a server in "Databases only", in the app plan's dump
// hook and in database plans.
func TestSQLiteDatabases(t *testing.T) {
	if _, err := exec.LookPath(dbdump.SQLiteTool); err != nil {
		t.Skip("sqlite3 not installed")
	}
	root := t.TempDir()
	vol := filepath.Join(root, "vol")
	db := filepath.Join(vol, "server-files", "account.sqlite")
	os.MkdirAll(filepath.Dir(db), 0o755)
	if out, err := exec.Command(dbdump.SQLiteTool, db, "CREATE TABLE a(x); CREATE TABLE b(y);").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	st, err := sqlitestore.NewMemorySqliteStore(t)
	if err != nil {
		t.Fatal(err)
	}
	ol, err := oplog.NewOpLog(st)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &v1.Config{Instance: "i", Repos: []*v1.Repo{{Id: "r", Guid: "g"}}}
	store := &config.MemoryStore{Config: cfg}
	s := &Service{s: Settings{DumpDir: filepath.Join(root, "dumps"), DumpCommand: "relyper-dbdump", CoverageMaxAge: 48 * time.Hour}, d: Deps{Config: store, OpLog: ol}}
	s.inv = &discovery.Inventory{Docker: discovery.Host{Available: true}, Apps: []discovery.App{
		{ID: "easypanel:hosting_budget", Name: "budget", Kind: discovery.KindEasypanel, Services: []discovery.Service{{Name: "budget", State: "running",
			Data: []discovery.Data{{Type: "volume", Name: "hosting_budget_data", HostPath: "/var/lib/docker/volumes/hosting_budget_data/_data", BackupPath: vol, Class: discovery.ClassPersistent,
				SQLite: []string{"server-files/account.sqlite"}}}}}},
	}}
	s.invAt = time.Now()
	os.MkdirAll(s.InventoryDir(), 0o700)
	os.WriteFile(filepath.Join(s.InventoryDir(), InventoryReportName), []byte("{}"), 0o600)

	rep, err := s.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var item *CoverageItem
	for i, it := range rep.Apps[0].Items {
		if it.Kind == "database" {
			item = &rep.Apps[0].Items[i]
		}
	}
	if item == nil || item.Name != "sqlite server-files/account.sqlite" || item.State != StateUnprotected || item.Bytes <= 0 || item.Service != "budget" {
		t.Fatalf("SQLite item %+v in %+v", item, rep.Apps[0].Items)
	}
	if !strings.Contains(strings.Join(rep.Apps[0].Databases, ","), "sqlite") {
		t.Errorf("engines %v", rep.Apps[0].Databases)
	}

	// The app plan copies it before every backup.
	p, err := s.ProposeAppPlan(context.Background(), "easypanel:hosting_budget")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Databases) != 1 || p.HookCommand == "" {
		t.Fatalf("proposal %+v", p)
	}

	// "Databases only" lists it as a server with one database.
	servers := s.databaseServers(context.Background(), s.inv, cfg)
	if len(servers) != 1 || servers[0].Engine != "sqlite" || len(servers[0].Databases) != 1 {
		t.Fatalf("servers %+v", servers)
	}
	d := servers[0].Databases[0]
	if d.Name != db || d.Label != "server-files/account.sqlite" || d.Objects != 2 || d.Bytes <= 0 || !d.Single || servers[0].Bytes != d.Bytes {
		t.Fatalf("database %+v", d)
	}
	if !hasRunningDatabase(s.inv.Apps[0]) {
		t.Error("app with SQLite not in scope databases")
	}

	// A database plan with it.
	res := s.createDatabasePlans(context.Background(), []DatabaseChoice{
		{Plan: "budget", App: "easypanel:hosting_budget", Service: "budget", Database: db},
		{Plan: "budget", App: "easypanel:hosting_budget", Service: "budget", Database: filepath.Join(vol, "other.sqlite")},
	}, "r", "15 */6 * * *", CreateAppPlanRequest{Retention: DefaultRetention()}, "test")
	if len(res) != 2 || res[0].Error == "" || res[1].Error != "" {
		t.Fatalf("results %+v", res)
	}
	cfg, _ = store.Get()
	if _, _, sel := HookSet(cfg.Plans[0]); len(sel) != 1 || sel[0].Database != db {
		t.Fatalf("selection %+v", sel)
	}
	servers = s.databaseServers(context.Background(), s.inv, cfg)
	if got := servers[0].Databases[0].Plans; len(got) != 1 || got[0] != "db-budget" {
		t.Errorf("plans of the database: %v", got)
	}
}

// "All, also new ones" with exclusions: the plan keeps "*" and "!name",
// an exclusion without "*" is refused, and the list shows the plan.
func TestAllDatabasesExcept(t *testing.T) {
	root := t.TempDir()
	st, err := sqlitestore.NewMemorySqliteStore(t)
	if err != nil {
		t.Fatal(err)
	}
	ol, err := oplog.NewOpLog(st)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &v1.Config{Instance: "i", Repos: []*v1.Repo{{Id: "r", Guid: "g"}}}
	store := &config.MemoryStore{Config: cfg}
	s := &Service{s: Settings{DumpDir: filepath.Join(root, "dumps"), DumpCommand: "relyper-dbdump", CoverageMaxAge: 48 * time.Hour}, d: Deps{Config: store, OpLog: ol}}
	s.inv = &discovery.Inventory{Docker: discovery.Host{Available: true}, Apps: []discovery.App{
		{ID: "compose:hosting", Name: "hosting", Kind: discovery.KindCompose, Services: []discovery.Service{{Name: "db", State: "running", Database: &discovery.Database{Engine: discovery.EnginePostgres}}}},
	}}
	s.invAt = time.Now()
	os.MkdirAll(s.InventoryDir(), 0o700)
	os.WriteFile(filepath.Join(s.InventoryDir(), InventoryReportName), []byte("{}"), 0o600)
	res := s.createDatabasePlans(context.Background(), []DatabaseChoice{
		{Plan: "main", App: "compose:hosting", Service: "db", Database: "*"},
		{Plan: "main", App: "compose:hosting", Service: "db", Database: "!legacy"},
		{Plan: "other", App: "compose:hosting", Service: "db", Database: "!shop"},
	}, "r", "15 */6 * * *", CreateAppPlanRequest{Retention: DefaultRetention()}, "test")
	var errs int
	for _, r := range res {
		if r.Error != "" {
			errs++
		}
	}
	cfg, _ = store.Get()
	if errs != 1 || len(cfg.Plans) != 1 {
		t.Fatalf("results %+v, plans %d", res, len(cfg.Plans))
	}
	if cmd := cfg.Plans[0].Hooks[0].GetActionCommand().GetCommand(); !strings.HasSuffix(cmd, "'compose:hosting|db|*' 'compose:hosting|db|!legacy'") {
		t.Fatalf("hook %q", cmd)
	}
	servers := s.databaseServers(context.Background(), s.inv, cfg)
	if len(servers) != 1 || len(servers[0].Plans) != 0 || len(servers[0].AllPlans) != 1 || servers[0].AllPlans[0].Except[0] != "legacy" {
		t.Fatalf("servers %+v", servers)
	}
	rep, err := s.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range rep.Apps[0].Items {
		if it.Kind == "database" && it.Name == "postgres" && !strings.Contains(it.Detail, "all databases (also new ones) except legacy") {
			t.Errorf("item %+v", it)
		}
	}
}

func TestGuardOutdatedFingerprint(t *testing.T) {
	a, b := dbdump.PolicyFingerprint(), dbdump.PolicyFingerprint()
	if a == "" || a != b {
		t.Fatalf("fingerprint %q %q", a, b)
	}
}
