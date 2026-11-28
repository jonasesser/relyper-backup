package infra

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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

// Database plans: single databases and whole servers of several apps in
// one plan, read back from the hook, and counted in the coverage.
func TestDatabasePlans(t *testing.T) {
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
	pg := &discovery.Database{Engine: discovery.EnginePostgres}
	s.inv = &discovery.Inventory{Docker: discovery.Host{Available: true}, Apps: []discovery.App{
		{ID: "compose:hosting", Name: "hosting", Kind: discovery.KindCompose, Services: []discovery.Service{{Name: "db", State: "running", Database: pg}}},
		{ID: "compose:cache", Name: "cache", Kind: discovery.KindCompose, Services: []discovery.Service{{Name: "redis", State: "running", Database: &discovery.Database{Engine: discovery.EngineRedis}}}},
		{ID: "compose:shop", Name: "shop", Kind: discovery.KindCompose, Services: []discovery.Service{{Name: "web", State: "running",
			DatabaseLinks: []discovery.DatabaseLink{{Engine: discovery.EnginePostgres, Database: "shop", Var: "DATABASE_URL", App: "compose:hosting", Service: "db"}}}}},
	}}
	s.invAt = time.Now()
	os.MkdirAll(s.InventoryDir(), 0o700)
	os.WriteFile(filepath.Join(s.InventoryDir(), InventoryReportName), []byte("{}"), 0o600)

	opts := CreateAppPlanRequest{Retention: DefaultRetention()}
	res := s.createDatabasePlans(context.Background(), []DatabaseChoice{
		{Plan: "Main", App: "compose:hosting", Service: "db", Database: "shop"},
		{Plan: "main", App: "compose:hosting", Service: "db", Database: "crm"},
		{Plan: "main", App: "compose:cache", Service: "redis", Database: "*"},
		{Plan: "other", App: "compose:cache", Service: "redis", Database: "0"},
		{Plan: "bad", App: "compose:hosting", Service: "db", Database: "x'; rm -rf /"},
	}, "r", "15 */6 * * *", opts, "test")
	cfg, _ = store.Get()
	var ok, failed int
	for _, r := range res {
		if r.Error != "" {
			failed++
		} else {
			ok++
		}
	}
	if ok != 1 || failed != 2 || len(cfg.Plans) != 1 {
		t.Fatalf("results %+v, plans %d", res, len(cfg.Plans))
	}
	p := cfg.Plans[0]
	key, dir, sel := HookSet(p)
	want := []dbdump.Selection{{App: "compose:hosting", Service: "db", Database: "shop"}, {App: "compose:hosting", Service: "db", Database: "crm"}, {App: "compose:cache", Service: "redis", Database: "*"}}
	if p.Id != "db-main" || key != "dbset:main" || dir != s.s.DumpDir || !slices.Equal(sel, want) {
		t.Fatalf("plan %s key %s dir %s sel %v hook %q", p.Id, key, dir, sel, p.Hooks[0].GetActionCommand().GetCommand())
	}
	if id, _ := HookApp(p); id != key {
		t.Fatalf("HookApp %q", id)
	}

	// The last dump found another database on the server that no plan has.
	dumpDir := dbdump.Dir(s.s.DumpDir, key)
	b, _ := json.Marshal(dbdump.Manifest{App: key, Unselected: []string{"compose:hosting|db|legacy"}})
	os.WriteFile(filepath.Join(dumpDir, dbdump.ManifestName), b, 0o600)
	now := time.Now().UnixMilli()
	id := strings.Repeat("b", 64)
	if err := ol.Add(&v1.Operation{InstanceId: "i", RepoId: "r", RepoGuid: "g", PlanId: p.Id, SnapshotId: id, UnixTimeStartMs: now, Status: v1.OperationStatus_STATUS_SUCCESS,
		Op: &v1.Operation_OperationIndexSnapshot{OperationIndexSnapshot: &v1.OperationIndexSnapshot{Snapshot: &v1.ResticSnapshot{Id: id, UnixTimeMs: now, Paths: p.Paths}}}}); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	items := map[string][]CoverageItem{}
	for _, a := range rep.Apps {
		for _, it := range a.Items {
			if it.Kind == "database" || it.Kind == "app_definition" {
				items[a.App] = append(items[a.App], it)
			}
		}
	}
	find := func(app, name string) *CoverageItem {
		for i, it := range items[app] {
			if it.Name == name {
				return &items[app][i]
			}
		}
		return nil
	}
	if it := find("compose:hosting", "postgres"); it == nil || it.State != StateProtected || it.Plan != "db-main" || !strings.Contains(it.Detail, "crm, shop") && !strings.Contains(it.Detail, "shop, crm") {
		t.Errorf("hosting database %+v", it)
	}
	if it := find("compose:hosting", "postgres legacy"); it == nil || it.State != StateUnprotected {
		t.Errorf("database in no plan %+v (%v)", it, items["compose:hosting"])
	}
	if it := find("compose:cache", "redis"); it == nil || it.State != StateProtected || !strings.Contains(it.Detail, "whole server") {
		t.Errorf("redis %+v", it)
	}
	for _, it := range items["compose:cache"] {
		if it.Kind == "app_definition" && it.State != StateProtected {
			t.Errorf("definition of an app whose database is in a database plan: %+v", it)
		}
	}

	// The setup lists the servers with the apps that use their databases;
	// without Docker the databases themselves are not read.
	servers := s.databaseServers(context.Background(), s.inv, cfg)
	if len(servers) != 2 || servers[1].AppName != "hosting" || !slices.Equal(servers[1].UsedBy, []string{"shop"}) || servers[0].Error == "" {
		t.Fatalf("servers %+v", servers)
	}
	if !slices.Contains(servers[0].Plans, "db-main") {
		t.Errorf("whole-server plan not listed: %+v", servers[0])
	}

	// The recovery guide of an app whose databases are only in a database
	// plan loads them from that plan's dumps, limited to its servers.
	if pl := s.appPlan(cfg, s.inv.Find("compose:hosting")); pl == nil || pl.Id != "db-main" {
		t.Fatalf("app plan of hosting: %v", pl)
	}
	g, err := s.AppRecoveryGuide(context.Background(), "compose:hosting", "")
	if err != nil {
		t.Fatal(err)
	}
	var cmd string
	for _, st := range g.Steps {
		if st.Title == "Load the databases of database plan db-main" {
			cmd = st.Commands[len(st.Commands)-1]
		}
		if st.Title == "Load the databases" {
			t.Errorf("app dump step without an app dump plan: %v", st.Commands)
		}
	}
	if !strings.Contains(cmd, "dbset-main'/restore-databases.sh") || !strings.Contains(cmd, "'--service=hosting.db' 'hosting.db=db'") {
		t.Fatalf("guide command %q (%+v)", cmd, g.Steps)
	}

	// The databases in the last dump can be chosen; the guide then loads
	// only them, with their users, before the app starts.
	b, _ = json.Marshal(dbdump.Manifest{App: key, Dumps: []dbdump.Dump{
		{Service: "hosting.db", Engine: discovery.EnginePostgres, File: "a.sql", Database: "shop", Users: []string{"shop_user"}},
		{Service: "hosting.db", Engine: discovery.EnginePostgres, File: "b.sql", Database: "crm"},
	}})
	os.WriteFile(filepath.Join(dumpDir, dbdump.ManifestName), b, 0o600)
	g, err = s.AppRecoveryGuideFor(context.Background(), "compose:hosting", "", []string{"hosting.db/shop"})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Databases) != 2 || g.Databases[0].Key != "hosting.db/shop" || !g.Databases[0].Single || !slices.Equal(g.Databases[0].Users, []string{"shop_user"}) || g.Databases[0].Plan != "db-main" {
		t.Fatalf("guide databases %+v", g.Databases)
	}
	var titles []string
	cmd = ""
	for _, st := range g.Steps {
		titles = append(titles, st.Title)
		if st.Title == "Load the chosen databases" {
			cmd = strings.Join(st.Commands, "\n")
		}
	}
	if !strings.Contains(cmd, "'--database=hosting.db/shop' 'hosting.db=db'") || strings.Contains(cmd, "crm") || slices.ContainsFunc(titles, func(t string) bool { return strings.HasPrefix(t, "Load the databases") }) {
		t.Fatalf("limited guide %q %v", cmd, titles)
	}
	if i, j := slices.Index(titles, "Load the chosen databases"), slices.Index(titles, "Check the app"); i < 0 || j < i {
		t.Fatalf("step order %v", titles)
	}
	if _, err := s.AppRecoveryGuideFor(context.Background(), "compose:hosting", "", []string{"hosting.db/gone"}); err == nil {
		t.Fatal("unknown database accepted")
	}
}
