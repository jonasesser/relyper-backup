package infra

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"google.golang.org/protobuf/proto"
)

// AppPlan is a proposed or created backup plan for an app.
type AppPlan struct {
	App         string   `json:"app"`
	PlanID      string   `json:"plan_id"`
	RepoID      string   `json:"repo_id,omitempty"`
	Paths       []string `json:"paths"`
	DumpDir     string   `json:"dump_dir,omitempty"`
	HookCommand string   `json:"hook_command,omitempty"`
	Databases   []string `json:"databases,omitempty"`
	Skipped     []string `json:"skipped,omitempty"` // data that cannot be backed up from here, with the reason
	Warnings    []string `json:"warnings,omitempty"`
	Notes       []string `json:"notes,omitempty"` // information, no problem
	// Items is everything the plan can back up, with a default choice.
	// Paths holds the chosen ones; Excludes the paths of items that are
	// not chosen but lie inside a chosen directory.
	Items    []PlanItem `json:"items"`
	Excludes []string   `json:"excludes,omitempty"`
	// Sources says per Easypanel service where its code comes from and
	// whether the plan backs it up (plan of Easypanel itself only).
	Sources []ServiceSource `json:"sources,omitempty"`
	// ExcludePatterns are restic exclude patterns (names) that always apply.
	ExcludePatterns []string `json:"exclude_patterns,omitempty"`
}

// PlanItem is one path an app plan can back up.
type PlanItem struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // config, data, easypanel, dumps, inventory
	Service string `json:"service,omitempty"`
	Label   string `json:"label"`
	Class   string `json:"class,omitempty"`
	// Selected is the default choice; Required items cannot be left out.
	Selected bool   `json:"selected"`
	Required bool   `json:"required,omitempty"`
	Note     string `json:"note,omitempty"`
}

var planIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// DefaultPlanID is the plan ID suggested for an app.
func DefaultPlanID(appID string) string {
	id := "app-" + discovery.Slug(appID)
	id = strings.NewReplacer("compose-", "", "swarm_stack-", "stack-", "easypanel-", "ep-", "container-", "").Replace(id)
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}

// ProposeAppPlan shows what a plan for the app would contain.
func (s *Service) ProposeAppPlan(ctx context.Context, appID string) (*AppPlan, error) {
	if !discovery.ValidAppID(appID) {
		return nil, fmt.Errorf("invalid app ID %q", appID)
	}
	inv := s.Inventory(ctx, false)
	if !inv.Docker.Available {
		return nil, fmt.Errorf("docker is not available: %s", inv.Docker.Error)
	}
	app := inv.Find(appID)
	if app == nil {
		return nil, fmt.Errorf("app %q not found; list apps with the discovery first", appID)
	}
	p := &AppPlan{App: appID, PlanID: DefaultPlanID(appID)}
	seen := map[string]bool{}
	add := func(it PlanItem) {
		if it.Path == "" || seen[it.Path] {
			return
		}
		seen[it.Path] = true
		p.Items = append(p.Items, it)
	}
	// Configuration first: the whole compose project directory (compose
	// files, .env, override files), else the single compose files.
	for _, d := range app.ConfigDirs {
		if d.BackupPath == "" {
			p.Skipped = append(p.Skipped, "compose directory "+d.HostPath+" (with .env) is not mounted into Relyper Backup")
			continue
		}
		add(PlanItem{Path: d.BackupPath, Kind: "config", Label: "compose directory (compose files, .env, other files)", Selected: true})
	}
	for _, f := range app.Deployment {
		switch {
		case f.BackupPath == "":
			p.Skipped = append(p.Skipped, "deployment definition "+f.HostPath+" is not mounted into Relyper Backup")
		case !underAny(f.BackupPath, p.Items):
			add(PlanItem{Path: f.BackupPath, Kind: "config", Label: "deployment definition", Selected: true})
		}
	}
	// Easypanel keeps domains, Traefik routing, certificates and its own
	// settings in /etc/easypanel. They are shared by all services, so they
	// belong to the plan of Easypanel itself; an app plan takes only its
	// own service folder.
	if inv.Docker.Easypanel && isEasypanelApp(inv, app) {
		found := false
		for _, d := range inv.Docker.EasypanelConfig {
			if d.BackupPath == "" {
				continue
			}
			found = true
			if app.Kind == discovery.KindSystem {
				for _, e := range easypanelEntries(d.BackupPath) {
					label, wanted := easypanelEntryLabel(filepath.Base(e))
					it := PlanItem{Path: e, Kind: "easypanel", Label: label, Selected: wanted}
					if !wanted {
						it.Note = "not needed to set Easypanel up again; choose it if you want it"
					}
					add(it)
				}
				// From every service folder only what is needed to deploy
				// it again; data in volumes/ is in the app plans.
				for _, ps := range easypanelFolders(d.BackupPath) {
					items, src := easypanelRestoreItems(filepath.Join(d.BackupPath, "projects", ps[0], ps[1]), ps[0], ps[1], easypanelImage(inv, ps[0], ps[1]))
					for _, it := range items {
						add(it)
					}
					p.Sources = append(p.Sources, src)
				}
				p.ExcludePatterns = easypanelBuildPatterns
				p.Notes = append(p.Notes, "Code is backed up only for services whose code was uploaded (no Git, no image or template); see the sources list. Git data, dependencies and build output ("+strings.Join(easypanelBuildPatterns, ", ")+") are excluded everywhere in this plan.")
				continue
			}
			// The service folder: code/ holds the source Easypanel builds
			// from (and files you added), volumes/ the bind-mounted data.
			for _, ps := range easypanelServices(inv, app) {
				dir := filepath.Join(d.BackupPath, "projects", ps[0], ps[1])
				if st, err := os.Stat(dir); err == nil && st.IsDir() {
					add(PlanItem{Path: dir, Kind: "config", Service: ps[1], Label: "Easypanel service folder " + ps[0] + "/" + ps[1] + " (code/: source and files of the service; volumes/: its mounted data)", Selected: true})
				}
			}
			p.Notes = append(p.Notes, "The Easypanel settings (environment variables, domains, ports, Traefik routes, certificates) are shared by all services; they are backed up by the plan of Easypanel itself ("+DefaultPlanID(discovery.EasypanelSystemID)+").")
		}
		if !found {
			p.Skipped = append(p.Skipped, "/etc/easypanel is not mounted into Relyper Backup, so this plan has none of the Easypanel settings: environment variables, domains, ports, Traefik routes and TLS certificates, and the service's code folder. Mount /etc/easypanel:/etc/easypanel:ro into relyper-backup (see DEPLOYMENT.md), then open this preview again.")
		}
	}
	for _, svc := range app.Services {
		if svc.State == "remote" {
			p.Skipped = append(p.Skipped, svc.Name+": runs on another Swarm node")
			continue
		}
		if svc.Database != nil {
			p.Databases = append(p.Databases, svc.Name+" ("+svc.Database.Engine+")")
			if svc.State == "stopped" {
				p.Warnings = append(p.Warnings, svc.Name+" is stopped; while it stays stopped its files are backed up instead of a dump")
			} else if svc.State != "running" {
				p.Warnings = append(p.Warnings, svc.Name+" is not running; the dump before each backup will fail until it runs")
			}
		}
		// relyper: SQLite databases in the volumes are copied consistently
		// into the dump directory before each backup.
		for _, db := range dbdump.ServiceSQLite(svc) {
			p.Databases = append(p.Databases, svc.Name+" (sqlite "+db.Rel+")")
		}
		if svc.UnsupportedDatabase != "" {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s (%s) has no dump support; its files are backed up as files, which is not consistent while it runs", svc.Name, svc.UnsupportedDatabase))
		}
		for _, d := range svc.Data {
			name := d.Name
			if name == "" {
				name = d.HostPath
			}
			label := fmt.Sprintf("%s %s → %s", d.Type, name, d.ContainerPath)
			switch {
			case d.Type == "tmpfs":
				continue // in memory only
			case d.Class == discovery.ClassSource:
				continue // backed up through the apps that own the data
			case d.DatabaseFiles:
				continue // the dump protects them
			case d.BackupPath == "":
				p.Skipped = append(p.Skipped, fmt.Sprintf("%s: %s is not mounted into Relyper Backup", svc.Name, d.HostPath))
			case !discovery.Backed(d.Class):
				add(PlanItem{Path: d.BackupPath, Kind: "data", Service: svc.Name, Label: label, Class: d.Class,
					Note: d.Class + " data is usually rebuilt by the app; choose it if you need it"})
			default:
				add(PlanItem{Path: d.BackupPath, Kind: "data", Service: svc.Name, Label: label, Class: d.Class, Selected: true})
			}
		}
	}
	if len(p.Databases) > 0 {
		if strings.ContainsAny(s.s.DumpDir, `'"\$`+"`") {
			return nil, errors.New("the dump directory contains characters that are not allowed")
		}
		p.DumpDir = dbdump.Dir(s.s.DumpDir, appID)
		p.HookCommand = fmt.Sprintf("%s dump --dir '%s' '%s'", s.s.DumpCommand, s.s.DumpDir, appID)
		p.Items = append([]PlanItem{{Path: p.DumpDir, Kind: "dumps", Label: "database dumps (made right before every backup)", Selected: true, Required: true}}, p.Items...)
	}
	if len(p.Items) == 0 {
		p.Warnings = append(p.Warnings, "This app has no data Relyper Backup can read: the plan backs up its definition (images, mounts, ports, domains) in the recovery report.")
	}
	// The recovery report travels with every app snapshot.
	p.Items = append(p.Items, PlanItem{Path: s.InventoryDir(), Kind: "inventory", Label: "recovery report (services, images, domains, ports, restore order)", Selected: true, Required: true})
	p.choose(nil)
	return p, nil
}

// choose sets Paths and Excludes from the selected items. selected nil keeps
// the defaults; otherwise it names the chosen item paths.
func (p *AppPlan) choose(selected []string) error {
	if selected != nil {
		want := map[string]bool{}
		for _, x := range selected {
			want[x] = true
		}
		known := map[string]bool{}
		for i := range p.Items {
			it := &p.Items[i]
			known[it.Path] = true
			it.Selected = it.Required || want[it.Path]
		}
		for _, x := range selected {
			if !known[x] {
				return fmt.Errorf("%s is not part of this app; choose from the proposed items", x)
			}
		}
	}
	p.Paths, p.Excludes = nil, nil
	for _, it := range p.Items {
		if it.Selected {
			p.Paths = append(p.Paths, it.Path)
		}
	}
	for _, it := range p.Items {
		if !it.Selected && underAnyPath(it.Path, p.Paths) {
			p.Excludes = append(p.Excludes, it.Path)
		}
	}
	p.Excludes = append(p.Excludes, p.ExcludePatterns...)
	return nil
}

func underAnyPath(x string, dirs []string) bool {
	for _, d := range dirs {
		if x != d && strings.HasPrefix(x, strings.TrimSuffix(d, "/")+"/") {
			return true
		}
	}
	return false
}

func underAny(x string, items []PlanItem) bool {
	for _, it := range items {
		if x == it.Path || strings.HasPrefix(x, strings.TrimSuffix(it.Path, "/")+"/") {
			return true
		}
	}
	return false
}

func isEasypanelApp(inv *discovery.Inventory, app *discovery.App) bool {
	if app.Kind == discovery.KindEasypanel || app.Kind == discovery.KindSystem || app.Project != "" {
		return true
	}
	for _, m := range app.Members {
		if a := inv.Find(m); a != nil && a.ID != app.ID && isEasypanelApp(inv, a) {
			return true
		}
	}
	for _, d := range app.ConfigDirs {
		if strings.HasPrefix(d.HostPath, "/etc/easypanel/projects/") {
			return true
		}
	}
	for _, d := range app.Deployment {
		if strings.HasPrefix(d.HostPath, "/etc/easypanel/projects/") {
			return true
		}
	}
	return false
}

// easypanelEntries lists the entries of an Easypanel directory without the
// projects directory (app data is in the app plans).
func easypanelEntries(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.Name() == "projects" {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

// CreateAppPlanRequest creates a plan for an app.
type CreateAppPlanRequest struct {
	AppID     string
	RepoID    string
	PlanID    string              // optional
	Schedule  *v1.Schedule        // optional, default daily 02:30 local time
	Retention *v1.RetentionPolicy // optional, default 7 daily, 4 weekly, 12 monthly
	// Excludes (glob patterns) and BackupFlags (e.g. --limit-upload) are
	// optional.
	Excludes    []string
	BackupFlags []string
	// Paths chooses among the proposed items (nil: the defaults).
	Paths []string
}

// DefaultSchedule and DefaultRetention for app plans.
func DefaultSchedule() *v1.Schedule {
	return &v1.Schedule{Schedule: &v1.Schedule_Cron{Cron: "30 2 * * *"}, Clock: v1.Schedule_CLOCK_LOCAL}
}

func DefaultRetention() *v1.RetentionPolicy {
	return &v1.RetentionPolicy{Policy: &v1.RetentionPolicy_PolicyTimeBucketed{PolicyTimeBucketed: &v1.RetentionPolicy_TimeBucketedCounts{Daily: 7, Weekly: 4, Monthly: 12}}}
}

// CreateAppPlan creates the backup plan for an app: its data paths and, if
// it has databases, the dump directory plus a hook that dumps the databases
// right before every backup and fails the backup if a dump fails.
func (s *Service) CreateAppPlan(ctx context.Context, req CreateAppPlanRequest, actor string) (*AppPlan, error) {
	p, err := s.ProposeAppPlan(ctx, req.AppID)
	if err != nil {
		return nil, err
	}
	if req.PlanID != "" {
		p.PlanID = req.PlanID
	}
	if err := p.choose(req.Paths); err != nil {
		return nil, err
	}
	if !planIDRe.MatchString(p.PlanID) {
		return nil, fmt.Errorf("invalid plan ID %q", p.PlanID)
	}
	p.RepoID = req.RepoID
	sched, ret := req.Schedule, req.Retention
	if sched == nil {
		sched = DefaultSchedule()
	}
	if ret == nil {
		ret = DefaultRetention()
	}
	// The inventory directory must exist before the first backup; the
	// report in it is refreshed hourly.
	if _, err := os.Stat(filepath.Join(s.InventoryDir(), InventoryReportName)); err != nil {
		if err := s.WriteInventory(ctx); err != nil {
			return nil, fmt.Errorf("writing the recovery inventory: %w", err)
		}
	}
	plan := &v1.Plan{Id: p.PlanID, Repo: req.RepoID, Paths: p.Paths, Schedule: sched, Retention: ret, Excludes: append(append([]string{}, p.Excludes...), req.Excludes...), BackupFlags: req.BackupFlags}
	if p.HookCommand != "" {
		if err := os.MkdirAll(p.DumpDir, 0o700); err != nil {
			return nil, fmt.Errorf("creating the dump directory: %w", err)
		}
		plan.Hooks = []*v1.Hook{{
			Conditions: []v1.Hook_Condition{v1.Hook_CONDITION_SNAPSHOT_START},
			OnError:    v1.Hook_ON_ERROR_FATAL,
			Action:     &v1.Hook_ActionCommand{ActionCommand: &v1.Hook_Command{Command: p.HookCommand}},
		}}
	}
	if err := s.addPlan(plan, req.RepoID); err != nil {
		s.record(actor, "app_plan.create", "error", req.AppID+": "+err.Error())
		return nil, err
	}
	s.record(actor, "app_plan.create", "ok", fmt.Sprintf("%s -> plan %s, repository %s, %d paths", req.AppID, plan.Id, req.RepoID, len(plan.Paths)))
	return p, nil
}

// addPlan adds a new plan to the configuration.
func (s *Service) addPlan(plan *v1.Plan, repoID string) error {
	return s.d.Config.Transform(func(cfg *v1.Config) (*v1.Config, error) {
		for _, x := range cfg.Plans {
			if x.Id == plan.Id {
				return nil, fmt.Errorf("a plan with ID %q already exists", plan.Id)
			}
		}
		found := false
		for _, r := range cfg.Repos {
			if r.Id == repoID {
				found = true
				if r.OriginInstanceId != "" {
					return nil, errors.New("the repository is managed by another instance")
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("repository %q not found", repoID)
		}
		cfg.Plans = append(cfg.Plans, proto.Clone(plan).(*v1.Plan))
		cfg.Modno++
		return cfg, nil
	})
}

// DumpNow dumps the databases of an app into the dump directory, outside a
// backup (e.g. to test that dumps work).
func (s *Service) DumpNow(ctx context.Context, appID, actor string) (*dbdump.Manifest, error) {
	if s.docker == nil {
		return nil, errors.New("docker is not available")
	}
	inv := s.Inventory(ctx, true)
	app := inv.Find(appID)
	if app == nil {
		return nil, fmt.Errorf("app %q not found", appID)
	}
	if !s.lock("dump:" + appID) {
		return nil, errors.New("a dump of this app is already running")
	}
	defer s.unlock("dump:" + appID)
	m, err := dbdump.DumpApp(ctx, s.docker, app, s.s.DumpDir, nil)
	if err != nil {
		s.record(actor, "dump", "error", appID+": "+err.Error())
		return nil, err
	}
	s.record(actor, "dump", "ok", fmt.Sprintf("%s: %d dumps", appID, len(m.Dumps)))
	return m, nil
}

// easypanelServices returns the Easypanel (project, service) pairs of an
// app, also of the members of a group.
func easypanelServices(inv *discovery.Inventory, app *discovery.App) [][2]string {
	var out [][2]string
	if app.Kind == discovery.KindEasypanel && app.Project != "" {
		if svc, ok := strings.CutPrefix(app.ID, discovery.KindEasypanel+":"+app.Project+"_"); ok {
			out = append(out, [2]string{app.Project, svc})
		}
	}
	for _, m := range app.Members {
		if a := inv.Find(m); a != nil && a.ID != app.ID {
			out = append(out, easypanelServices(inv, a)...)
		}
	}
	return out
}

// easypanelFolders lists the (project, service) folders below
// <dir>/projects, also of services that are not running.
func easypanelFolders(dir string) [][2]string {
	var out [][2]string
	projects, _ := os.ReadDir(filepath.Join(dir, "projects"))
	for _, pr := range projects {
		if !pr.IsDir() {
			continue
		}
		svcs, _ := os.ReadDir(filepath.Join(dir, "projects", pr.Name()))
		for _, sv := range svcs {
			if sv.IsDir() {
				out = append(out, [2]string{pr.Name(), sv.Name()})
			}
		}
	}
	return out
}

// easypanelBuildPatterns are rebuilt on deploy: Git data, dependencies and
// build output.
var easypanelBuildPatterns = []string{".git", "node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo", "dist", "build", ".cache", "__pycache__", ".venv", "venv", "target"}

// deployFile matches the files needed to deploy a service again.
var deployFile = regexp.MustCompile(`(?i)^(\.env.*|.*compose.*\.ya?ml|dockerfile.*|containerfile|.*\.dockerfile|nixpacks\.toml|procfile|caddyfile|.*\.conf)$`)

// ServiceSource is where the code of an Easypanel service comes from.
type ServiceSource struct {
	Service string `json:"service"` // project/service
	// Source: git, upload, image, unknown.
	Source string `json:"source"`
	Image  string `json:"image,omitempty"`
	Code   bool   `json:"code"` // code/ is backed up
	Reason string `json:"reason"`
}

// easypanelImage returns the image of a running Easypanel service.
func easypanelImage(inv *discovery.Inventory, project, service string) string {
	if a := inv.Find(discovery.KindEasypanel + ":" + project + "_" + service); a != nil {
		for _, sv := range a.Services {
			if sv.Image != "" {
				return sv.Image
			}
		}
	}
	return ""
}

// easypanelSource tells where a service's code comes from. Easypanel builds
// services from Git or uploaded code into images named easypanel/<project>/
// <service>; services from a Docker image or an app template run that image.
func easypanelSource(codeDir, image string) (string, string) {
	if st, err := os.Stat(filepath.Join(codeDir, ".git")); err == nil && st.IsDir() {
		return "git", "from Git; fetched again on deploy"
	}
	switch {
	case image == "":
		return "unknown", "service not running, source unknown; only deployment files"
	case strings.HasPrefix(image, "easypanel/"):
		return "upload", "uploaded or written in Easypanel (built by Easypanel, no Git)"
	default:
		return "image", "runs the image " + image + " (Docker image or app template); nothing to keep"
	}
}

// easypanelRestoreItems returns what the Easypanel plan takes from a service
// folder: the deployment files at the top of code/ and the files at the top
// of the service folder; the whole code/ only for code that was uploaded
// (build output is excluded by easypanelBuildPatterns). Never volumes/ or
// other folders, which hold mounted app data.
func easypanelRestoreItems(dir, project, service, image string) ([]PlanItem, ServiceSource) {
	name := project + "/" + service
	svc := project + "_" + service
	codeDir := filepath.Join(dir, "code")
	source, reason := easypanelSource(codeDir, image)
	src := ServiceSource{Service: name, Source: source, Image: image, Reason: reason}
	var out []PlanItem
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, src
	}
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.Name() == "code" && e.IsDir():
			if source == "upload" {
				src.Code = true
				out = append(out, PlanItem{Path: p, Kind: "config", Service: svc, Label: name + ": code/ (uploaded, no Git; without dependencies and build output)", Selected: true})
				continue
			}
			files, _ := os.ReadDir(p)
			for _, f := range files {
				if f.Type().IsRegular() && deployFile.MatchString(f.Name()) {
					out = append(out, PlanItem{Path: filepath.Join(p, f.Name()), Kind: "config", Service: svc, Label: name + ": " + f.Name() + " (deployment file; code " + source + ")", Selected: true})
				}
			}
		case e.Type().IsRegular():
			out = append(out, PlanItem{Path: p, Kind: "config", Service: svc, Label: name + ": " + e.Name(), Selected: true})
		}
		// volumes/ and other folders (data/, mounts) hold data the service
		// mounts; it belongs to the plan of the app.
	}
	return out, src
}

// easypanelEntryLabel says what an entry of /etc/easypanel holds.
func easypanelEntryLabel(name string) (string, bool) {
	switch name {
	case "data":
		return "Easypanel settings database: projects, services, environment variables, domains, ports, deploy sources", true
	case "traefik":
		return "Easypanel: Traefik routes and TLS certificates (domains)", true
	case "backups":
		return "Easypanel's own backup files (database backups made by Easypanel)", false
	case "actions":
		return "Easypanel deploy and action history (logs)", false
	case "logs", "tmp", "cache":
		return "Easypanel " + name + "/", false
	default:
		return "Easypanel: " + name, true
	}
}
