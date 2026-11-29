// Relyper-owned tests: the plan of Easypanel itself lists its files before
// every backup.
package infra

import (
	"context"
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
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/easypanel"
)

func easypanelTestService(t *testing.T, plans ...*v1.Plan) (*Service, *config.MemoryStore, string) {
	t.Helper()
	root := t.TempDir()
	ep := filepath.Join(root, "easypanel")
	for _, d := range []string{"data", "traefik", "backups", "projects/web/site/code/.git"} {
		os.MkdirAll(filepath.Join(ep, d), 0o700)
	}
	os.WriteFile(filepath.Join(ep, "projects/web/site/code/.env"), []byte("A=1"), 0o600)
	st, err := sqlitestore.NewMemorySqliteStore(t)
	if err != nil {
		t.Fatal(err)
	}
	ol, err := oplog.NewOpLog(st)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &v1.Config{Instance: "i", Repos: []*v1.Repo{{Id: "r", Guid: "g"}}, Plans: plans}
	store := &config.MemoryStore{Config: cfg}
	s := &Service{s: Settings{DumpDir: filepath.Join(root, "dumps"), DumpCommand: "relyper-dbdump", CoverageMaxAge: 48 * time.Hour}, d: Deps{Config: store, OpLog: ol}}
	s.inv = &discovery.Inventory{Docker: discovery.Host{Available: true, Easypanel: true,
		EasypanelConfig: []discovery.DeploymentFile{{HostPath: "/etc/easypanel", BackupPath: ep}}},
		Apps: []discovery.App{
			{ID: discovery.EasypanelSystemID, Name: "Easypanel", Kind: discovery.KindSystem, Services: []discovery.Service{{Name: "easypanel", State: "running"}}},
			{ID: "easypanel:web_site", Name: "site", Kind: discovery.KindEasypanel, Project: "web", Services: []discovery.Service{{Name: "site", State: "running", Image: "x:1"}}},
		}}
	s.invAt = time.Now()
	os.MkdirAll(s.InventoryDir(), 0o700)
	os.WriteFile(filepath.Join(s.InventoryDir(), InventoryReportName), []byte("{}"), 0o600)
	return s, store, ep
}

func coverageStates(t *testing.T, s *Service) map[string]map[string]string {
	t.Helper()
	rep, err := s.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	for _, a := range rep.Apps {
		out[a.App] = map[string]string{}
		for _, it := range a.Items {
			out[a.App][it.Kind] = it.State
		}
	}
	return out
}

// A service added after the plan was created is in the plan: the hook
// lists it before the next backup. A settings entry left out stays out.
func TestEasypanelPlanFindsNewServices(t *testing.T) {
	s, store, ep := easypanelTestService(t)
	ctx := context.Background()
	if _, err := s.CreateAppPlan(ctx, CreateAppPlanRequest{AppID: discovery.EasypanelSystemID, RepoID: "r",
		Paths: []string{filepath.Join(ep, "data"), filepath.Join(ep, "projects/web/site/code/.env")}}, "test"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := store.Get()
	p := cfg.Plans[0]
	file := filepath.Join(s.s.DumpDir, "_easypanel", easypanel.PathsFileName)
	if !hasPathsHook(p) || !slices.Equal(p.BackupFlags, []string{"--files-from-verbatim=" + file}) {
		t.Fatalf("hook %v flags %v", p.Hooks, p.BackupFlags)
	}
	if !slices.Contains(p.Excludes, filepath.Join(ep, "traefik")) || slices.Contains(p.Paths, filepath.Join(ep, "data")) {
		t.Fatalf("paths %v excludes %v", p.Paths, p.Excludes)
	}
	// A new service with uploaded code appears in Easypanel.
	os.MkdirAll(filepath.Join(ep, "projects/shop/api/code/node_modules"), 0o700)
	os.WriteFile(filepath.Join(ep, "projects/shop/api/code/server.js"), []byte("x"), 0o600)
	s.inv.Apps = append(s.inv.Apps, discovery.App{ID: "easypanel:shop_api", Name: "api", Kind: discovery.KindEasypanel, Project: "shop",
		Services: []discovery.Service{{Name: "api", State: "running", Image: "easypanel/shop/api:latest"}}})
	st := coverageStates(t, s)
	// No snapshot yet: covered by the plan, not yet in a snapshot.
	if st["easypanel:shop_api"]["service_folder"] != StateNotInSnapshot {
		t.Errorf("new service: %v", st["easypanel:shop_api"])
	}
	if st[discovery.EasypanelSystemID]["easypanel_settings"] != StateUnprotected {
		t.Errorf("traefik was left out, settings: %v", st[discovery.EasypanelSystemID])
	}
	// The cached config is not changed by the coverage.
	if cfg, _ := store.Get(); len(cfg.Plans[0].Paths) != len(p.Paths) {
		t.Fatal("coverage changed the plan")
	}
	// What the hook writes.
	got, err := easypanel.Refresh(ep, file, easypanel.Images(s.inv))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(ep, "data"), filepath.Join(ep, "projects/shop/api/code"), filepath.Join(ep, "projects/web/site/code/.env"), filepath.Join(ep, "traefik")}
	if lines, _ := easypanel.ReadPaths(file); !slices.Equal(lines, want) || len(got) != 4 {
		t.Fatalf("list %v, want %v", lines, want)
	}
	// Without Docker the source of the code is unknown: the code folder of
	// the last list is kept.
	if _, err := easypanel.Refresh(ep, file, nil); err != nil {
		t.Fatal(err)
	}
	if lines, _ := easypanel.ReadPaths(file); !slices.Equal(lines, want) {
		t.Fatalf("fallback list %v", lines)
	}
	if _, err := easypanel.Refresh(filepath.Join(ep, "projects"), file, nil); err == nil {
		t.Fatal("a directory without data/ must fail")
	}
}

// A plan with the old fixed list is changed so it lists its files itself,
// keeping what was chosen.
func TestMigrateEasypanelPlan(t *testing.T) {
	s, store, ep := easypanelTestService(t)
	old := &v1.Plan{Id: "app-system-easypanel", Repo: "r", Excludes: []string{".git"}, BackupFlags: []string{"--limit-upload=100"},
		Paths: []string{filepath.Join(ep, "data"), filepath.Join(ep, "backups"), filepath.Join(ep, "projects/web/site/code/.env"),
			filepath.Join(ep, "projects/gone/svc/code/.env"), "/srv/extra", s.InventoryDir()}}
	cfg, _ := store.Get()
	cfg.Plans = []*v1.Plan{old}
	os.MkdirAll(filepath.Join(ep, "projects/shop/api/code"), 0o700)
	os.WriteFile(filepath.Join(ep, "projects/shop/api/code/.env"), []byte("x"), 0o600)
	if err := s.migrateEasypanelPlan(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg, _ = store.Get()
	p := cfg.Plans[0]
	if !hasPathsHook(p) || len(p.Hooks) != 1 || p.BackupFlags[0] != filesFromFlag+filepath.Join(s.s.DumpDir, "_easypanel", easypanel.PathsFileName) || p.BackupFlags[1] != "--limit-upload=100" {
		t.Fatalf("hooks %v flags %v", p.Hooks, p.BackupFlags)
	}
	wantPaths := []string{filepath.Join(s.s.DumpDir, "_easypanel"), filepath.Join(ep, "backups"), s.InventoryDir(), "/srv/extra"}
	slices.Sort(wantPaths)
	got := slices.Clone(p.Paths)
	slices.Sort(got)
	if !slices.Equal(got, wantPaths) {
		t.Fatalf("paths %v, want %v", got, wantPaths)
	}
	if !slices.Contains(p.Excludes, filepath.Join(ep, "traefik")) || !slices.Contains(p.Excludes, ".git") {
		t.Fatalf("traefik was not chosen and must stay out: %v", p.Excludes)
	}
	st := coverageStates(t, s)
	if st["easypanel:web_site"]["service_folder"] != StateNotInSnapshot {
		t.Errorf("site: %v", st["easypanel:web_site"])
	}
	// Running it again changes nothing.
	n := len(p.Paths)
	if err := s.migrateEasypanelPlan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := store.Get(); len(cfg.Plans[0].Paths) != n || len(cfg.Plans[0].Hooks) != 1 {
		t.Fatal("second run changed the plan")
	}
	if !strings.Contains(p.Hooks[0].GetActionCommand().GetCommand(), "easypanel-paths --root '"+ep+"'") {
		t.Fatal(p.Hooks[0])
	}
}
