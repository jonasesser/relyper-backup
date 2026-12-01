// Relyper-owned: what a plan backs up, in the terms of the apps on the
// host. Plan paths are host paths such as /var/lib/docker/volumes/<hash>/_data
// that say little on their own; the plan page shows them with the app,
// service, volume and container path they belong to.
package infra

import (
	"context"
	"errors"
	"path"
	"sort"
	"strings"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// PlanContents describes what a plan backs up.
type PlanContents struct {
	Plan string `json:"plan"`
	// Paths are the configured paths of the plan, each with what it is.
	Paths []PlanPath `json:"paths"`
	// Databases are the databases the plan dumps before every backup.
	Databases []PlanDatabase `json:"databases,omitempty"`
	// ListedFiles is set when the plan lists files before every backup
	// (Easypanel settings); they are not in Paths.
	ListedFiles string `json:"listed_files,omitempty"`
	// Excludes are the exclude patterns (case-sensitive and -insensitive).
	Excludes []string `json:"excludes,omitempty"`
}

// PlanPath is one configured path of a plan.
type PlanPath struct {
	Path string `json:"path"`
	// Kind: data, easypanel_service, dumps, inventory, deployment or
	// other (nothing on the host is known for the path).
	Kind string `json:"kind"`
	// App and Service it belongs to, when known.
	App     string `json:"app,omitempty"`
	Service string `json:"service,omitempty"`
	// Name is the volume name or a description; ContainerPath where the
	// data is mounted in the service.
	Name          string `json:"name,omitempty"`
	ContainerPath string `json:"container_path,omitempty"`
	Class         string `json:"class,omitempty"`
	// Excluded is set when an exclude of the plan removes the path.
	Excluded bool `json:"excluded,omitempty"`
}

// PlanDatabase is a database the plan dumps.
type PlanDatabase struct {
	App     string `json:"app,omitempty"`
	Service string `json:"service,omitempty"`
	// Database is a name, "*" for all databases of the server.
	Database string `json:"database"`
	// Except lists databases left out of "*".
	Except []string `json:"except,omitempty"`
}

// ErrPlanNotFound is returned for an unknown plan ID.
var ErrPlanNotFound = errors.New("plan not found")

// PlanContents returns what a plan backs up.
func (s *Service) PlanContents(ctx context.Context, planID string) (*PlanContents, error) {
	cfg, err := s.cfg()
	if err != nil {
		return nil, err
	}
	var plan *v1.Plan
	for _, p := range cfg.GetPlans() {
		if p.GetId() == planID {
			plan = p
		}
	}
	if plan == nil {
		return nil, ErrPlanNotFound
	}
	return planContents(plan, s.Inventory(ctx, false), s.s.DumpDir, s.InventoryDir()), nil
}

func planContents(plan *v1.Plan, inv *discovery.Inventory, dumpDir, inventoryDir string) *PlanContents {
	out := &PlanContents{Plan: plan.GetId(), Paths: []PlanPath{}}
	out.Excludes = append(append(out.Excludes, plan.GetExcludes()...), plan.GetIexcludes()...)
	appName := map[string]string{}
	if inv != nil {
		for _, a := range inv.Apps {
			appName[a.ID] = a.Name
		}
	}
	name := func(id string) string {
		if n := appName[id]; n != "" {
			return n
		}
		return id
	}

	for _, p := range plan.GetPaths() {
		entries := describePath(p, inv, dumpDir, inventoryDir)
		for i := range entries {
			entries[i].Excluded = excluded(entries[i].Path, plan.GetExcludes())
		}
		out.Paths = append(out.Paths, entries...)
	}
	sort.SliceStable(out.Paths, func(i, j int) bool {
		a, b := out.Paths[i], out.Paths[j]
		if (a.App == "") != (b.App == "") {
			return a.App != "" // known apps first
		}
		if a.App != b.App {
			return strings.ToLower(a.App) < strings.ToLower(b.App)
		}
		return a.Service+a.ContainerPath < b.Service+b.ContainerPath
	})

	if _, _, sel := HookSet(plan); sel != nil {
		idx := map[string]int{}
		for _, x := range sel {
			k := x.App + "|" + x.Service
			if ex := x.Excluded(); ex != "" {
				if i, ok := idx[k]; ok {
					out.Databases[i].Except = append(out.Databases[i].Except, ex)
				}
				continue
			}
			if x.Database == dbdump.AllDatabases {
				idx[k] = len(out.Databases)
			}
			out.Databases = append(out.Databases, PlanDatabase{App: name(x.App), Service: x.Service, Database: x.Database})
		}
	} else if appID, _ := HookApp(plan); appID != "" {
		out.Databases = append(out.Databases, PlanDatabase{App: name(appID), Database: dbdump.AllDatabases})
	}
	for _, h := range plan.GetHooks() {
		if easypanelPathsRe.MatchString(h.GetActionCommand().GetCommand()) {
			out.ListedFiles = "Easypanel settings and service folders, listed again before every backup (new services are included automatically)"
		}
	}
	return out
}

// describePath says what a configured path is. A path that holds the data
// of several services (e.g. a whole volume directory) gives one entry per
// service data it contains. Broad mounts (a bind of "/", Relyper Backup's
// own read-only view of all volumes) never win over the specific volume.
func describePath(p string, inv *discovery.Inventory, dumpDir, inventoryDir string) []PlanPath {
	clean := path.Clean(p)
	switch {
	case inventoryDir != "" && under(clean, inventoryDir):
		return []PlanPath{{Path: p, Kind: "inventory", Name: "recovery report"}}
	case dumpDir != "" && under(clean, dumpDir):
		return []PlanPath{{Path: p, Kind: "dumps", Name: "database dumps"}}
	case inv == nil:
		return []PlanPath{{Path: p, Kind: "other"}}
	}
	// Easypanel keeps each service's files in projects/<project>/<service>.
	for _, d := range inv.Docker.EasypanelConfig {
		root := path.Join(d.BackupPath, "projects")
		if d.BackupPath == "" || !under(clean, root) || clean == root {
			continue
		}
		parts := strings.SplitN(strings.TrimPrefix(clean, root+"/"), "/", 3)
		if len(parts) < 2 {
			return []PlanPath{{Path: p, Kind: "easypanel_service", Name: "Easypanel project folder " + parts[0]}}
		}
		e := PlanPath{Path: p, Kind: "easypanel_service", App: parts[0] + "_" + parts[1], Name: "Easypanel service folder"}
		for _, a := range inv.Apps {
			if a.Kind == discovery.KindEasypanel && a.ID == "easypanel:"+parts[0]+"_"+parts[1] {
				e.App = a.Name
			}
		}
		return []PlanPath{e}
	}

	type match struct {
		a discovery.App
		s discovery.Service
		d discovery.Data
	}
	var inside []match // data the plan path is equal to or lies in
	var out []PlanPath
	seen := map[string]bool{}
	for _, a := range inv.Apps {
		if a.Kind == discovery.KindGroup {
			continue // groups repeat their members' services
		}
		for _, svc := range a.Services {
			for _, d := range svc.Data {
				if d.BackupPath == "" || d.Class == discovery.ClassSource || path.Clean(d.BackupPath) == "/" {
					continue
				}
				switch {
				case under(clean, d.BackupPath):
					inside = append(inside, match{a, svc, d})
				case under(d.BackupPath, clean) && !seen[d.BackupPath+"|"+svc.Name]:
					seen[d.BackupPath+"|"+svc.Name] = true
					out = append(out, dataEntry(p, a, svc, d))
				}
			}
		}
	}
	// Only the most specific data the path lies in describes it.
	best := 0
	for _, m := range inside {
		if l := len(path.Clean(m.d.BackupPath)); l > best {
			best = l
		}
	}
	for _, m := range inside {
		if len(path.Clean(m.d.BackupPath)) == best && !seen[m.d.BackupPath+"|"+m.s.Name] {
			seen[m.d.BackupPath+"|"+m.s.Name] = true
			out = append(out, dataEntry(p, m.a, m.s, m.d))
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, a := range inv.Apps {
		for _, f := range append(append([]discovery.DeploymentFile{}, a.Deployment...), a.ConfigDirs...) {
			if f.BackupPath != "" && (under(clean, f.BackupPath) || under(f.BackupPath, clean)) {
				return []PlanPath{{Path: p, Kind: "deployment", App: a.Name, Name: "deployment files"}}
			}
		}
	}
	return []PlanPath{{Path: p, Kind: "other"}}
}

func dataEntry(p string, a discovery.App, svc discovery.Service, d discovery.Data) PlanPath {
	n := d.Name
	if n == "" {
		n = d.HostPath
	}
	clean, base := path.Clean(p), path.Clean(d.BackupPath)
	cp := d.ContainerPath
	if strings.HasPrefix(clean, base+"/") {
		cp = path.Join(cp, strings.TrimPrefix(clean, base))
	}
	return PlanPath{Path: p, Kind: "data", App: a.Name, Service: svc.Name, Name: n, ContainerPath: cp, Class: d.Class}
}
