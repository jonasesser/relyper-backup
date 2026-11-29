// Relyper-owned: database plans. A database plan dumps chosen databases of
// one or more database servers (a whole server or single databases on it)
// before each backup; its hook is
//
//	relyper-dbdump dump --dir '<dump dir>' 'dbset:<name>' 'app|service|database' ...
//
// The setup wizard lists every database server with its databases, their
// sizes and the apps that use them, and creates these plans.
package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

var setHookRe = regexp.MustCompile(`dump --dir '([^']+)' '(dbset:[^']+)'((?: '[^']+')+)`)

// dbSetPlan is a plan with a database plan hook.
type dbSetPlan struct {
	plan *v1.Plan
	key  string
	dir  string // dump base directory
	sel  []dbdump.Selection
}

// HookSet returns the key, dump base directory and selection of a database
// plan, or "" when the plan is none.
func HookSet(p *v1.Plan) (key, dir string, sel []dbdump.Selection) {
	appID, _ := HookApp(p) // also checks the hook runs before the snapshot
	if !strings.HasPrefix(appID, dbdump.SetKeyPrefix) {
		return "", "", nil
	}
	for _, h := range p.GetHooks() {
		m := setHookRe.FindStringSubmatch(h.GetActionCommand().GetCommand())
		if m == nil || m[2] != appID {
			continue
		}
		for _, q := range strings.Split(strings.TrimSpace(m[3]), " ") {
			x, err := dbdump.ParseSelection(strings.Trim(q, "'"))
			if err != nil {
				return "", "", nil
			}
			sel = append(sel, x)
		}
		return m[2], m[1], sel
	}
	return "", "", nil
}

func dbSetPlans(cfg *v1.Config) []dbSetPlan {
	var out []dbSetPlan
	for _, p := range cfg.GetPlans() {
		if key, dir, sel := HookSet(p); key != "" {
			out = append(out, dbSetPlan{plan: p, key: key, dir: dir, sel: sel})
		}
	}
	return out
}

// selects returns the databases a plan chooses on a server ("*" = all).
func (p dbSetPlan) selects(appID, service string) []string {
	var dbs []string
	for _, x := range p.sel {
		if x.App == appID && x.Service == service {
			dbs = append(dbs, x.Database)
		}
	}
	return dbs
}

// manifest reads the last local dump manifest of the plan.
func (p dbSetPlan) manifest() *dbdump.Manifest {
	b, err := os.ReadFile(filepath.Join(dbdump.Dir(p.dir, p.key), dbdump.ManifestName))
	if err != nil {
		return nil
	}
	var m dbdump.Manifest
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

// serverOf returns the app and service name a database service is known by
// in database plans: groups list their members' services as
// "<member name>.<service>".
func serverOf(inv *discovery.Inventory, app discovery.App, svc discovery.Service) (string, string) {
	if svc.Member == "" {
		return app.ID, svc.Name
	}
	if m := inv.Find(svc.Member); m != nil {
		return m.ID, strings.TrimPrefix(svc.Name, m.Name+".")
	}
	return svc.Member, svc.Name
}

// setCoverage evaluates the database plans that dump a server. It returns
// the best item over those plans (nil when no plan chooses the server) and
// items for databases found on the server by the last dump that no plan
// chooses.
func (s *Service) setCoverage(cfg *v1.Config, runs map[string]planRun, sets []dbSetPlan, appID, service string, base CoverageItem, now time.Time) (*CoverageItem, []CoverageItem) {
	var best *CoverageItem
	chosen := map[string]bool{}
	leftOut := map[string]string{} // excluded database -> plan
	whole := false
	var unselected []string
	for _, p := range sets {
		dbs := p.selects(appID, service)
		if len(dbs) == 0 {
			continue
		}
		dir := dbdump.Dir(p.dir, p.key)
		it := mergeItem(base, s.evaluate(cfg, runs, []*v1.Plan{p.plan}, dir, now))
		it.Path = dir
		if dbdump.WholeServer(dbs) {
			whole = true
			it.Detail = joinDetail("whole server in database plan "+p.plan.Id, it.Detail)
		} else {
			what := "databases " + strings.Join(dbs, ", ")
			if ex := dbdump.Exclusions(dbs); len(ex) > 0 {
				// relyper: all databases, also new ones, except ex.
				what = "all databases (also new ones) except " + strings.Join(ex, ", ")
				for _, x := range ex {
					leftOut[x] = p.plan.Id
				}
			}
			for _, d := range dbs {
				chosen[d] = true
			}
			it.Detail = joinDetail(what+" in database plan "+p.plan.Id, it.Detail)
			if m := p.manifest(); m != nil {
				for _, u := range m.Unselected {
					if x, err := dbdump.ParseSelection(u); err == nil && x.App == appID && x.Service == service {
						unselected = append(unselected, x.Database)
					}
				}
			}
		}
		if best == nil || stateRank[it.State] < stateRank[best.State] {
			c := it
			best = &c
		}
	}
	if best == nil || whole {
		return best, nil
	}
	var missing []CoverageItem
	sort.Strings(unselected)
	for _, d := range slices.Compact(unselected) {
		if !chosen[d] {
			detail := "database " + d + " on this server is in no database plan"
			if p := leftOut[d]; p != "" {
				detail = "left out of database plan " + p
			}
			missing = append(missing, CoverageItem{Service: base.Service, Kind: "database", Name: base.Name + " " + d, State: StateUnprotected, Detail: detail})
		}
	}
	return best, missing
}

func joinDetail(a, b string) string {
	if b == "" {
		return a
	}
	return a + "; " + b
}

// DatabaseServer is a database server in the database setup: its
// databases, their sizes and the apps that use them.
type DatabaseServer struct {
	App     string `json:"app"`
	AppName string `json:"app_name"`
	Service string `json:"service"`
	Engine  string `json:"engine"`
	State   string `json:"state"`
	// Bytes is the size of all its databases in the server; -1 unknown.
	Bytes       int64           `json:"bytes"`
	PerDatabase bool            `json:"per_database"`
	Databases   []DatabaseEntry `json:"databases"`
	// UsedBy are apps that connect to the server without naming a
	// database (or naming one that does not exist).
	UsedBy []string `json:"used_by,omitempty"`
	// Plans are existing plans that dump the whole server.
	Plans []string `json:"plans,omitempty"`
	// AllPlans are existing plans that dump all databases (also new ones)
	// except some.
	AllPlans []AllPlan `json:"all_plans,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// AllPlan is a plan with all databases of a server except Except.
type AllPlan struct {
	Plan   string   `json:"plan"`
	Except []string `json:"except"`
}

// DatabaseEntry is one database on a server.
type DatabaseEntry struct {
	dbdump.DatabaseInfo
	// UsedBy are the apps whose environment points to this database.
	UsedBy []string `json:"used_by,omitempty"`
	// Plans are existing database plans that choose it.
	Plans []string `json:"plans,omitempty"`
}

// databaseServers inspects every running database server.
func (s *Service) databaseServers(ctx context.Context, inv *discovery.Inventory, cfg *v1.Config) []DatabaseServer {
	sets := dbSetPlans(cfg)
	type use struct{ app, db string }
	uses := map[string][]use{} // "app|service" -> users
	for _, a := range inv.Apps {
		if a.Kind == discovery.KindGroup {
			continue
		}
		for _, svc := range a.Services {
			for _, l := range svc.DatabaseLinks {
				if l.App == "" || l.App == a.ID {
					continue // external, or the app's own database
				}
				uses[l.App+"|"+l.Service] = append(uses[l.App+"|"+l.Service], use{a.Name, l.Database})
			}
		}
	}
	var out []DatabaseServer
	for _, a := range inv.Apps {
		if a.Kind == discovery.KindGroup {
			continue
		}
		for _, svc := range a.Services {
			if svc.Database == nil || svc.State == "remote" {
				continue
			}
			ds := DatabaseServer{App: a.ID, AppName: a.Name, Service: svc.Name, Engine: svc.Database.Engine, State: svc.State, Bytes: -1}
			for _, p := range cfg.GetPlans() {
				if id, _ := HookApp(p); id == a.ID {
					ds.Plans = append(ds.Plans, p.Id)
				}
			}
			for _, p := range sets {
				if dbdump.WholeServer(p.selects(a.ID, svc.Name)) {
					ds.Plans = append(ds.Plans, p.plan.Id)
				}
				if ex := dbdump.Exclusions(p.selects(a.ID, svc.Name)); len(ex) > 0 {
					ds.AllPlans = append(ds.AllPlans, AllPlan{Plan: p.plan.Id, Except: ex})
				}
			}
			if svc.State != "running" || s.docker == nil {
				ds.Error = "not running; its databases are listed once it runs"
			} else if info, err := dbdump.Inspect(ctx, s.docker, svc); err != nil {
				ds.Error = err.Error()
			} else {
				ds.Bytes, ds.PerDatabase = info.Bytes, info.PerDatabase
				for _, d := range info.Databases {
					e := DatabaseEntry{DatabaseInfo: d}
					for _, p := range sets {
						if dbdump.Covers(p.selects(a.ID, svc.Name), d.Name) {
							e.Plans = append(e.Plans, p.plan.Id)
						}
					}
					ds.Databases = append(ds.Databases, e)
				}
			}
			var users []string
			for _, u := range uses[a.ID+"|"+svc.Name] {
				i := slices.IndexFunc(ds.Databases, func(e DatabaseEntry) bool { return e.Name == u.db })
				if i >= 0 {
					if !slices.Contains(ds.Databases[i].UsedBy, u.app) {
						ds.Databases[i].UsedBy = append(ds.Databases[i].UsedBy, u.app)
					}
				} else if !slices.Contains(users, u.app) {
					users = append(users, u.app)
				}
			}
			// A server with one database is used by everything that links
			// to the server.
			if len(ds.Databases) == 1 {
				for _, u := range users {
					if !slices.Contains(ds.Databases[0].UsedBy, u) {
						ds.Databases[0].UsedBy = append(ds.Databases[0].UsedBy, u)
					}
				}
				users = nil
			}
			ds.UsedBy = users
			out = append(out, ds)
		}
		// relyper: SQLite databases in the volumes of the app's services.
		for _, svc := range a.Services {
			if svc.Database != nil || svc.State == "remote" {
				continue
			}
			found := dbdump.ServiceSQLite(svc)
			if len(found) == 0 {
				continue
			}
			ds := DatabaseServer{App: a.ID, AppName: a.Name, Service: svc.Name, Engine: discovery.EngineSQLite, State: svc.State, PerDatabase: true}
			for _, p := range sets {
				if dbdump.WholeServer(p.selects(a.ID, svc.Name)) {
					ds.Plans = append(ds.Plans, p.plan.Id)
				}
				if ex := dbdump.Exclusions(p.selects(a.ID, svc.Name)); len(ex) > 0 {
					ds.AllPlans = append(ds.AllPlans, AllPlan{Plan: p.plan.Id, Except: ex})
				}
			}
			for _, p := range cfg.GetPlans() {
				if id, _ := HookApp(p); id == a.ID {
					ds.Plans = append(ds.Plans, p.Id)
				}
			}
			for _, f := range found {
				objects, err := dbdump.SQLiteTables(ctx, f.Path)
				if err != nil {
					objects = -1
				}
				e := DatabaseEntry{DatabaseInfo: dbdump.DatabaseInfo{Name: f.Path, Label: f.Rel, Objects: objects, Bytes: dbdump.SQLiteSize(f.Path), Single: dbdump.ValidSQLitePath(f.Path)}}
				ds.Bytes += max(e.Bytes, 0)
				for _, p := range sets {
					if dbdump.Covers(p.selects(a.ID, svc.Name), f.Path) {
						e.Plans = append(e.Plans, p.plan.Id)
					}
				}
				ds.Databases = append(ds.Databases, e)
			}
			out = append(out, ds)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].AppName != out[j].AppName {
			return out[i].AppName < out[j].AppName
		}
		return out[i].Service < out[j].Service
	})
	return out
}

// DatabaseChoice puts one database (or a whole server, Database "*") into
// the database plan named Plan. Choices with the same plan name share one
// plan.
type DatabaseChoice struct {
	Plan     string `json:"plan"`
	App      string `json:"app"`
	Service  string `json:"service"`
	Database string `json:"database"`
}

// DatabasePlanKey is the dump key of the database plan with this name.
func DatabasePlanKey(name string) string { return dbdump.SetKeyPrefix + discovery.NormalizeTag(name) }

// DatabaseSetPlanID is the plan ID of the database plan with this name.
func DatabaseSetPlanID(name string) string {
	id := "db-" + discovery.NormalizeTag(name)
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}

// createDatabasePlans creates one plan per plan name.
func (s *Service) createDatabasePlans(ctx context.Context, choices []DatabaseChoice, repo string, cron string, req CreateAppPlanRequest, actor string) []SetupResult {
	inv := s.Inventory(ctx, false)
	byPlan := map[string][]dbdump.Selection{}
	var names []string
	var out []SetupResult
	for _, c := range choices {
		name := discovery.NormalizeTag(c.Plan)
		if name == "" {
			out = append(out, SetupResult{App: c.App, Error: "invalid plan name " + fmt.Sprintf("%q", c.Plan) + " (letters, digits, '-', '_', '.')"})
			continue
		}
		x := dbdump.Selection{App: c.App, Service: c.Service, Database: c.Database}
		if err := checkChoice(inv, x); err != nil {
			out = append(out, SetupResult{App: c.App, Error: err.Error()})
			continue
		}
		if _, ok := byPlan[name]; !ok {
			names = append(names, name)
		}
		if !slices.Contains(byPlan[name], x) {
			byPlan[name] = append(byPlan[name], x)
		}
	}
	// relyper: an exclusion only makes sense next to "all databases" of the
	// same server in the same plan.
	for _, name := range names {
		var kept []dbdump.Selection
		for _, x := range byPlan[name] {
			if x.Excluded() != "" && !slices.Contains(byPlan[name], dbdump.Selection{App: x.App, Service: x.Service, Database: dbdump.AllDatabases}) {
				out = append(out, SetupResult{App: x.App, Error: fmt.Sprintf("%s: %s is excluded but all databases of %s are not in plan %s", x.App, x.Excluded(), x.Service, name)})
				continue
			}
			kept = append(kept, x)
		}
		byPlan[name] = kept
	}
	for _, name := range names {
		if len(byPlan[name]) == 0 {
			continue
		}
		key := DatabasePlanKey(name)
		res := SetupResult{App: key}
		p, err := s.createDatabasePlan(ctx, name, byPlan[name], repo, cron, req, actor)
		if err != nil {
			res.Error = err.Error()
		} else {
			res.PlanID = p.Id
		}
		out = append(out, res)
	}
	return out
}

func checkChoice(inv *discovery.Inventory, x dbdump.Selection) error {
	if err := x.Validate(); err != nil {
		return err
	}
	a := inv.Find(x.App)
	if a == nil || a.Kind == discovery.KindGroup {
		return fmt.Errorf("app %q not found", x.App)
	}
	i := slices.IndexFunc(a.Services, func(s discovery.Service) bool { return s.Name == x.Service })
	if i < 0 || a.Services[i].Database == nil && len(dbdump.ServiceSQLite(a.Services[i])) == 0 {
		return fmt.Errorf("%s has no database service %s", a.Name, x.Service)
	}
	if a.Services[i].Database == nil {
		// An excluded file may be gone already; a named one must exist.
		if x.Database != dbdump.AllDatabases && x.Excluded() == "" && !slices.ContainsFunc(dbdump.ServiceSQLite(a.Services[i]), func(f dbdump.SQLiteDB) bool { return f.Path == x.Database }) {
			return fmt.Errorf("%s.%s: no SQLite database %s", a.Name, x.Service, x.Database)
		}
		return nil
	}
	if x.Database != dbdump.AllDatabases && a.Services[i].Database.Engine == discovery.EngineRedis {
		return fmt.Errorf("%s.%s: Redis is dumped as a whole server", a.Name, x.Service)
	}
	return nil
}

func (s *Service) createDatabasePlan(ctx context.Context, name string, sel []dbdump.Selection, repo, cron string, req CreateAppPlanRequest, actor string) (*v1.Plan, error) {
	if strings.ContainsAny(s.s.DumpDir, `'"\$`+"`") {
		return nil, errors.New("the dump directory contains characters that are not allowed")
	}
	key := DatabasePlanKey(name)
	if !discovery.ValidAppID(key) {
		return nil, fmt.Errorf("invalid plan name %q", name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s dump --dir '%s' '%s'", s.s.DumpCommand, s.s.DumpDir, key)
	for _, x := range sel {
		fmt.Fprintf(&b, " '%s'", x.String())
	}
	dir := dbdump.Dir(s.s.DumpDir, key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating the dump directory: %w", err)
	}
	if _, err := os.Stat(filepath.Join(s.InventoryDir(), InventoryReportName)); err != nil {
		if err := s.WriteInventory(ctx); err != nil {
			return nil, fmt.Errorf("writing the recovery inventory: %w", err)
		}
	}
	plan := &v1.Plan{
		Id: DatabaseSetPlanID(name), Repo: repo,
		// The recovery report says which images and settings the
		// databases ran with.
		Paths:       []string{dir, s.InventoryDir()},
		Schedule:    &v1.Schedule{Schedule: &v1.Schedule_Cron{Cron: cron}, Clock: v1.Schedule_CLOCK_LOCAL},
		Retention:   req.Retention,
		Excludes:    req.Excludes,
		BackupFlags: req.BackupFlags,
		Hooks: []*v1.Hook{{
			Conditions: []v1.Hook_Condition{v1.Hook_CONDITION_SNAPSHOT_START},
			OnError:    v1.Hook_ON_ERROR_FATAL,
			Action:     &v1.Hook_ActionCommand{ActionCommand: &v1.Hook_Command{Command: b.String()}},
		}},
	}
	if err := s.addPlan(plan, repo); err != nil {
		s.record(actor, "database_plan.create", "error", plan.Id+": "+err.Error())
		return nil, err
	}
	s.record(actor, "database_plan.create", "ok", fmt.Sprintf("plan %s, repository %s, %d databases", plan.Id, repo, len(sel)))
	return plan, nil
}
