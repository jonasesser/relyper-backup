// Relyper-owned tests for the description of what a plan backs up.
package infra

import (
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

func TestPlanContents(t *testing.T) {
	inv := &discovery.Inventory{
		Docker: discovery.Host{Available: true, Easypanel: true,
			EasypanelConfig: []discovery.DeploymentFile{{HostPath: "/etc/easypanel", BackupPath: "/etc/easypanel"}}},
		Apps: []discovery.App{
			{ID: "easypanel:hosting_rotki", Name: "rotki", Kind: discovery.KindEasypanel, Project: "hosting", Services: []discovery.Service{{Name: "rotki",
				Data: []discovery.Data{
					{Type: "volume", Name: "hosting_rotki_data", HostPath: "/var/lib/docker/volumes/hosting_rotki_data/_data", BackupPath: "/var/lib/docker/volumes/hosting_rotki_data/_data", ContainerPath: "/data", Class: discovery.ClassPersistent},
					{Type: "volume", Name: "hosting_rotki_logs", HostPath: "/var/lib/docker/volumes/hosting_rotki_logs/_data", BackupPath: "/var/lib/docker/volumes/hosting_rotki_logs/_data", ContainerPath: "/logs", Class: discovery.ClassLogs},
				}}}},
			// Relyper Backup itself reads all volumes through a source mount;
			// that must not claim the paths of other apps.
			{ID: "easypanel:hosting_backup", Name: "relyper-backup", Kind: discovery.KindEasypanel, Services: []discovery.Service{{Name: "backup",
				Data: []discovery.Data{{Type: "bind", HostPath: "/var/lib/docker/volumes", BackupPath: "/var/lib/docker/volumes", ContainerPath: "/var/lib/docker/volumes", Class: discovery.ClassSource}}}}},
			// A file browser with the whole host mounted claims nothing.
			{ID: "easypanel:hosting_fb", Name: "fb", Kind: discovery.KindEasypanel, Services: []discovery.Service{{Name: "fb",
				Data: []discovery.Data{{Type: "bind", HostPath: "/", BackupPath: "/", ContainerPath: "/srv", Class: discovery.ClassPersistent}}}}},
			{ID: "group:x", Name: "x", Kind: discovery.KindGroup, Services: []discovery.Service{{Name: "rotki.rotki",
				Data: []discovery.Data{{BackupPath: "/var/lib/docker/volumes/hosting_rotki_data/_data", Class: discovery.ClassPersistent}}}}},
		},
	}
	plan := &v1.Plan{Id: "others",
		Paths: []string{
			"/data/relyper/dumps/_inventory",
			"/var/lib/docker/volumes/hosting_rotki_data/_data/sub",
			"/etc/easypanel/projects/hosting/rotki",
			"/srv/other",
		},
		Excludes: []string{"node_modules"},
		Hooks: []*v1.Hook{{Conditions: []v1.Hook_Condition{v1.Hook_CONDITION_SNAPSHOT_START},
			Action: &v1.Hook_ActionCommand{ActionCommand: &v1.Hook_Command{Command: "relyper-dbdump dump --dir '/data/relyper/dumps' 'easypanel:hosting_rotki'"}}}},
	}
	c := planContents(plan, inv, "/data/relyper/dumps", "/data/relyper/dumps/_inventory")
	if len(c.Paths) != 4 {
		t.Fatalf("paths = %+v", c.Paths)
	}
	byPath := map[string]PlanPath{}
	for _, p := range c.Paths {
		byPath[p.Path] = p
	}
	if p := byPath["/var/lib/docker/volumes/hosting_rotki_data/_data/sub"]; p.Kind != "data" || p.App != "rotki" || p.Name != "hosting_rotki_data" || p.ContainerPath != "/data/sub" {
		t.Errorf("volume = %+v", p)
	}
	if p := byPath["/etc/easypanel/projects/hosting/rotki"]; p.Kind != "easypanel_service" || p.App != "rotki" {
		t.Errorf("easypanel folder = %+v", p)
	}
	if byPath["/data/relyper/dumps/_inventory"].Kind != "inventory" || byPath["/srv/other"].Kind != "other" {
		t.Errorf("paths = %+v", c.Paths)
	}
	if len(c.Databases) != 1 || c.Databases[0].App != "rotki" || c.Databases[0].Database != "*" {
		t.Errorf("databases = %+v", c.Databases)
	}
	if len(c.Excludes) != 1 || c.Paths[len(c.Paths)-1].Path != "/srv/other" {
		t.Errorf("excludes or order: %+v %+v", c.Excludes, c.Paths)
	}
}

func TestPlanContentsDatabasePlan(t *testing.T) {
	plan := &v1.Plan{Id: "db-others", Hooks: []*v1.Hook{{Conditions: []v1.Hook_Condition{v1.Hook_CONDITION_SNAPSHOT_START},
		Action: &v1.Hook_ActionCommand{ActionCommand: &v1.Hook_Command{Command: "relyper-dbdump dump --dir '/d' 'dbset:others' 'easypanel:a_db|db|*' 'easypanel:a_db|db|!tmp' 'easypanel:b|b|shop'"}}}}}
	if _, _, sel := HookSet(plan); sel == nil {
		t.Fatal("database plan hook not recognized")
	}
	inv := &discovery.Inventory{Apps: []discovery.App{{ID: "easypanel:a_db", Name: "a-db"}}}
	c := planContents(plan, inv, "/d", "/d/_inventory")
	if len(c.Databases) != 2 || c.Databases[0].App != "a-db" || c.Databases[0].Database != "*" || len(c.Databases[0].Except) != 1 || c.Databases[1].Database != "shop" || c.Databases[1].App != "easypanel:b" {
		t.Errorf("databases = %+v", c.Databases)
	}
}
