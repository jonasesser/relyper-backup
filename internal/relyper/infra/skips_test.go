// Relyper-owned tests of the "no backup wanted" marks.
package infra

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/config"
	"github.com/garethgeorge/backrest/internal/oplog"
	"github.com/garethgeorge/backrest/internal/oplog/sqlitestore"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

func TestSkips(t *testing.T) {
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
	s := &Service{s: Settings{DumpDir: filepath.Join(root, "dumps"), TagsPath: filepath.Join(root, "relyper-tags.json"), CoverageMaxAge: 48 * time.Hour},
		d: Deps{Config: &config.MemoryStore{Config: cfg}, OpLog: ol}}
	s.inv = &discovery.Inventory{Docker: discovery.Host{Available: true}, Apps: []discovery.App{
		{ID: "compose:cache", Name: "cache", Kind: discovery.KindCompose, Services: []discovery.Service{{Name: "redis", State: "running", Database: &discovery.Database{Engine: "redis"},
			Data: []discovery.Data{{Type: "volume", Name: "r", HostPath: "/v/r", BackupPath: "/v/r", Class: discovery.ClassPersistent, DatabaseFiles: true}}}}},
		{ID: "compose:shop", Name: "shop", Kind: discovery.KindCompose, Services: []discovery.Service{
			{Name: "db", State: "running", Database: &discovery.Database{Engine: "postgres"}},
			{Name: "redis", State: "running", Database: &discovery.Database{Engine: "redis"}}}},
	}}
	s.invAt = time.Now()
	if s.store, err = openStore(filepath.Join(root, "state.json")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	find := func(rep *CoverageReport, id string) AppCoverage {
		for _, a := range rep.Apps {
			if a.App == id {
				return a
			}
		}
		t.Fatalf("app %s missing", id)
		return AppCoverage{}
	}
	if err := s.SetSkip("compose:shop", "redis", "redis", true, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSkip("compose:cache", "", "", true, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSkip("group:x", "", "", true, "test"); err == nil {
		t.Fatal("groups cannot be marked")
	}
	rep, err := s.Coverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cache := find(rep, "compose:cache")
	if cache.Protection != ProtSkipped || !cache.Skipped || len(cache.Actions) != 0 {
		t.Fatalf("cache: %+v", cache)
	}
	shop := find(rep, "compose:shop")
	if shop.Protection == ProtSkipped || len(shop.SkippedDatabases) != 1 {
		t.Fatalf("shop: %s %v", shop.Protection, shop.SkippedDatabases)
	}
	for _, it := range shop.Items {
		if it.Kind == "database" && (it.Service == "redis") != (it.State == StateSkipped) {
			t.Errorf("shop item %s/%s: %s", it.Service, it.Name, it.State)
		}
	}
	// Marked apps are not counted on the dashboard.
	o, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if o.AppsTotal != 1 || o.Apps[ProtSkipped] != 1 {
		t.Fatalf("overview: %d %v", o.AppsTotal, o.Apps)
	}
	// Removing the mark brings the app back.
	if err := s.SetSkip("compose:cache", "", "", false, "test"); err != nil {
		t.Fatal(err)
	}
	rep, _ = s.Coverage(ctx)
	if p := find(rep, "compose:cache").Protection; p == ProtSkipped {
		t.Fatalf("still skipped: %s", p)
	}
}

// A single volume can be marked: it no longer counts as open, the other
// volumes of the app still do.
func TestSkipVolume(t *testing.T) {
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
	s := &Service{s: Settings{DumpDir: filepath.Join(root, "dumps"), TagsPath: filepath.Join(root, "relyper-tags.json"), CoverageMaxAge: 48 * time.Hour},
		d: Deps{Config: &config.MemoryStore{Config: cfg}, OpLog: ol}}
	s.inv = &discovery.Inventory{Docker: discovery.Host{Available: true}, Apps: []discovery.App{
		{ID: "compose:web", Name: "web", Kind: discovery.KindCompose, Services: []discovery.Service{{Name: "app", State: "running", Data: []discovery.Data{
			{Type: "volume", Name: "uploads", HostPath: "/v/uploads", BackupPath: "/v/uploads", ContainerPath: "/uploads", Class: discovery.ClassPersistent},
			{Type: "bind", HostPath: "/srv/history", ContainerPath: "/history", Class: discovery.ClassPersistent}, // not mounted into Relyper Backup
		}}}},
	}}
	s.invAt = time.Now()
	if s.store, err = openStore(filepath.Join(root, "state.json")); err != nil {
		t.Fatal(err)
	}
	coverage := func() AppCoverage {
		rep, err := s.Coverage(context.Background())
		if err != nil || len(rep.Apps) != 1 {
			t.Fatal(err, rep)
		}
		return rep.Apps[0]
	}
	if err := s.SetSkip("compose:web", "app", "/srv/history", true, "test"); err != nil {
		t.Fatal(err)
	}
	a := coverage()
	if a.Protection == ProtSkipped || len(a.SkippedItems) != 1 || a.SkippedItems[0] != "app|/srv/history" {
		t.Fatalf("one marked: %s %v", a.Protection, a.SkippedItems)
	}
	for _, it := range a.Items {
		if it.Kind == "data" && (it.Name == "/srv/history") != (it.State == StateSkipped) {
			t.Errorf("%s: %s", it.Name, it.State)
		}
	}
	if err := s.SetSkip("compose:web", "app", "uploads", true, "test"); err != nil {
		t.Fatal(err)
	}
	// The app definition is still open: marking every volume is not
	// marking the app.
	if a = coverage(); len(a.SkippedItems) != 2 {
		t.Fatalf("both marked: %v", a.SkippedItems)
	}
	if err := s.SetSkip("compose:web", "app", "uploads", false, "test"); err != nil {
		t.Fatal(err)
	}
	if a = coverage(); a.Protection == ProtSkipped || len(a.SkippedItems) != 1 {
		t.Fatalf("unmarked: %s %v", a.Protection, a.SkippedItems)
	}
}
