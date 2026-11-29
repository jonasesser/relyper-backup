// Relyper-owned: database plans that dump chosen databases of one or more
// database servers, and the inspection of a server's databases (names and
// sizes) for choosing them.
package dbdump

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/docker"
)

// AllDatabases selects the whole server: every database on it, also those
// created later, dumped together (and each on its own when there are
// several).
const AllDatabases = "*"

// ExcludePrefix marks a database the plan leaves out of AllDatabases
// ("!name"): every other database is dumped on its own, also ones created
// later, but not this one.
const ExcludePrefix = "!"

// Excluded returns the excluded database of an exclusion, or "".
func (s Selection) Excluded() string {
	if strings.HasPrefix(s.Database, ExcludePrefix) {
		return strings.TrimPrefix(s.Database, ExcludePrefix)
	}
	return ""
}

// Covers reports whether the databases chosen on a server (a plan's
// selection there) include the database name.
func Covers(dbs []string, name string) bool {
	all, named, excluded := splitSelection(dbs)
	return all && !slices.Contains(excluded, name) || slices.Contains(named, name)
}

// WholeServer reports whether the selection is the whole server without
// exclusions (dumped as one dump of the server).
func WholeServer(dbs []string) bool {
	all, _, excluded := splitSelection(dbs)
	return all && len(excluded) == 0
}

// Exclusions returns the databases excluded from all databases.
func Exclusions(dbs []string) []string {
	_, _, excluded := splitSelection(dbs)
	return excluded
}

// splitSelection splits the databases chosen on one server into whether
// all are chosen, the named ones and the excluded ones.
func splitSelection(dbs []string) (all bool, named, excluded []string) {
	for _, d := range dbs {
		switch {
		case d == AllDatabases:
			all = true
		case strings.HasPrefix(d, ExcludePrefix):
			excluded = append(excluded, strings.TrimPrefix(d, ExcludePrefix))
		default:
			named = append(named, d)
		}
	}
	return all, named, excluded
}

// Selection is one chosen database of a database plan.
type Selection struct {
	App      string `json:"app"`
	Service  string `json:"service"`
	Database string `json:"database"` // a database name or AllDatabases
}

var serviceNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// String is the form used in hook commands: "app|service|database".
func (s Selection) String() string { return s.App + "|" + s.Service + "|" + s.Database }

// Validate checks the parts; they go into a hook command line.
func (s Selection) Validate() error {
	if !discovery.ValidAppID(s.App) {
		return fmt.Errorf("invalid app ID %q", s.App)
	}
	if !serviceNameRe.MatchString(s.Service) {
		return fmt.Errorf("invalid service name %q", s.Service)
	}
	db := strings.TrimPrefix(s.Database, ExcludePrefix)
	if s.Database != AllDatabases && !ValidDatabaseName(db) && !ValidSQLitePath(db) {
		return fmt.Errorf("database name %q cannot be dumped on its own; choose the whole server", s.Database)
	}
	return nil
}

// ParseSelection reads "app|service|database".
func ParseSelection(v string) (Selection, error) {
	parts := strings.Split(v, "|")
	if len(parts) != 3 {
		return Selection{}, fmt.Errorf("invalid database selection %q (app|service|database)", v)
	}
	s := Selection{App: parts[0], Service: parts[1], Database: parts[2]}
	return s, s.Validate()
}

// SetKeyPrefix starts the key of a database plan; the key names its dump
// directory like an app ID does.
const SetKeyPrefix = "dbset:"

// DatabaseInfo is one database of a server.
type DatabaseInfo struct {
	Name string `json:"name"`
	// Objects are its tables, collections or keys.
	Objects int64 `json:"objects"`
	// Bytes is its size in the server (on disk, with indexes); -1 unknown.
	// A dump is usually smaller, compressed dumps (MongoDB) much smaller.
	Bytes int64 `json:"bytes"`
	// Single is false when the name cannot be dumped on its own.
	Single bool `json:"single"`
	// Users with access to it (owner and grants); empty when unknown.
	Users []string `json:"users,omitempty"`
	// Label is the name to show when Name is not one (SQLite: Name is the
	// file path, Label the path inside the volume).
	Label string `json:"label,omitempty"`
}

// ServerInfo describes the databases of one running database server.
type ServerInfo struct {
	Databases []DatabaseInfo `json:"databases"`
	// Bytes is the size of all databases (Redis: its memory use).
	Bytes int64 `json:"bytes"`
	// PerDatabase is true when single databases can be dumped on their own
	// (not Redis).
	PerDatabase bool `json:"per_database"`
}

// Inspect lists the databases of a running server with their sizes. It runs
// only the engine's fixed read-only scripts (allowed by the Docker guard).
func Inspect(ctx context.Context, c *docker.Client, s discovery.Service) (*ServerInfo, error) {
	if s.Database == nil {
		return nil, errors.New("not a database")
	}
	e, ok := engines[s.Database.Engine]
	if !ok {
		return nil, fmt.Errorf("no support for %s", s.Database.Engine)
	}
	if s.State != "running" || s.ContainerID == "" {
		return nil, fmt.Errorf("the database is not running on this host (%s)", s.State)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	stats, err := runCapture(ctx, c, s.ContainerID, e.stats)
	if err != nil {
		return nil, fmt.Errorf("listing the databases: %s", firstLine(err.Error()))
	}
	info := &ServerInfo{PerDatabase: e.dumpDB != "", Bytes: -1}
	sizes := map[string]int64{}
	if out, err := runCapture(ctx, c, s.ContainerID, e.sizes); err == nil {
		sizes = parseStats(out)
	}
	if v, ok := sizes["*"]; ok {
		info.Bytes = v
	}
	users := readUsers(ctx, c, s.ContainerID, e)
	counts := parseStats(stats)
	names := make([]string, 0, len(counts))
	for n := range counts {
		if !slices.Contains(e.skipDB, n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var total int64
	known := len(sizes) > 0 && info.Bytes < 0
	for _, n := range names {
		b, ok := sizes[n]
		if !ok {
			b, known = -1, false
		}
		total += max(b, 0)
		info.Databases = append(info.Databases, DatabaseInfo{Name: n, Objects: counts[n], Bytes: b, Single: info.PerDatabase && ValidDatabaseName(n), Users: users[n]})
	}
	if known {
		info.Bytes = total
	}
	return info, nil
}

// DumpSet dumps the chosen databases into Dir(base, key) and writes the
// manifest. A whole-server selection dumps like DumpApp; single databases
// are dumped on their own. A chosen database that no longer exists fails
// the dump, so the backup does not silently miss it.
func DumpSet(ctx context.Context, c *docker.Client, inv *discovery.Inventory, key string, sel []Selection, base string, log io.Writer) (*Manifest, error) {
	if log == nil {
		log = io.Discard
	}
	if !strings.HasPrefix(key, SetKeyPrefix) || !discovery.ValidAppID(key) || len(sel) == 0 {
		return nil, errors.New("invalid database plan")
	}
	type server struct {
		app *discovery.App
		svc discovery.Service
		dbs []string
	}
	var order []string
	servers := map[string]*server{}
	for _, x := range sel {
		if err := x.Validate(); err != nil {
			return nil, err
		}
		k := x.App + "|" + x.Service
		if servers[k] == nil {
			a := inv.Find(x.App)
			if a == nil {
				return nil, fmt.Errorf("app %s not found on this Docker host", x.App)
			}
			i := slices.IndexFunc(a.Services, func(s discovery.Service) bool { return s.Name == x.Service })
			if i < 0 || a.Services[i].Database == nil && len(ServiceSQLite(a.Services[i])) == 0 {
				return nil, fmt.Errorf("%s has no database service %s", x.App, x.Service)
			}
			servers[k] = &server{app: a, svc: a.Services[i]}
			order = append(order, k)
		}
		servers[k].dbs = append(servers[k].dbs, x.Database)
	}
	dir := Dir(base, key)
	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	m := &Manifest{App: key, CreatedAt: time.Now().UTC()}
	for _, x := range sel {
		m.Selection = append(m.Selection, x.String())
	}
	files := map[string]bool{}
	for _, k := range order {
		sv := servers[k]
		svc := sv.svc
		label := sv.app.Name + "." + svc.Name
		// relyper: a service without a database server whose volumes hold
		// SQLite databases ("*" = all of them, also ones added later). They
		// are copied whether the app runs or not.
		all, chosen, excluded := splitSelection(sv.dbs)
		if len(excluded) > 0 && !all {
			return nil, fmt.Errorf("%s: databases are excluded only from all databases (*)", label)
		}
		if svc.Database == nil {
			found := ServiceSQLite(svc)
			for _, want := range chosen {
				if !slices.ContainsFunc(found, func(f SQLiteDB) bool { return f.Path == want }) {
					return nil, fmt.Errorf("%s: SQLite database %s does not exist (any more)", label, want)
				}
			}
			for _, f := range found {
				if !all && !slices.Contains(chosen, f.Path) || all && slices.Contains(excluded, f.Path) {
					m.Unselected = append(m.Unselected, Selection{App: sv.app.ID, Service: svc.Name, Database: f.Path}.String())
					continue
				}
				d, err := dumpSQLite(ctx, f, label, tmp, log)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", label, err)
				}
				m.Dumps = append(m.Dumps, *d)
			}
			continue
		}
		if svc.State == "stopped" {
			fmt.Fprintf(log, "%s: stopped Swarm service, no dump; its files are backed up as files\n", label)
			m.Stopped = append(m.Stopped, label)
			continue
		}
		if svc.State != "running" || svc.ContainerID == "" {
			return nil, fmt.Errorf("%s: database container is not running on this host (%s)", label, svc.State)
		}
		named := svc
		named.Name = label
		if all && len(excluded) == 0 {
			d, err := dumpOne(ctx, c, named, tmp, log)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", label, err)
			}
			m.Dumps = append(m.Dumps, *d)
			continue
		}
		e := engines[svc.Database.Engine]
		if e.dumpDB == "" {
			return nil, fmt.Errorf("%s: %s has no single databases; choose the whole server", label, svc.Database.Engine)
		}
		out, err := runCapture(ctx, c, svc.ContainerID, e.stats)
		if err != nil {
			return nil, fmt.Errorf("%s: reading database statistics: %w", label, err)
		}
		stats := parseStats(out)
		users := readUsers(ctx, c, svc.ContainerID, e)
		user := ""
		if svc.Database.Engine == discovery.EnginePostgres {
			if u, err := runCapture(ctx, c, svc.ContainerID, pgUserPrint); err == nil {
				user = strings.TrimSpace(u)
			}
		}
		// relyper: all databases except the excluded ones: every database
		// found now (also ones created after the plan) is dumped on its own.
		want := chosen
		if all {
			want = nil
			for n := range stats {
				if slices.Contains(e.skipDB, n) || slices.Contains(excluded, n) {
					continue
				}
				if !ValidDatabaseName(n) {
					fmt.Fprintf(log, "%s: database %q has characters that cannot be dumped on its own; it is not in this plan\n", label, n)
					continue
				}
				want = append(want, n)
			}
			sort.Strings(want)
			fmt.Fprintf(log, "%s: all databases except %s: %s\n", label, strings.Join(excluded, ", "), strings.Join(want, ", "))
		}
		for n := range stats {
			if !slices.Contains(want, n) && !slices.Contains(e.skipDB, n) {
				m.Unselected = append(m.Unselected, Selection{App: sv.app.ID, Service: svc.Name, Database: n}.String())
			}
		}
		for _, db := range want {
			count, ok := stats[db]
			if !ok {
				return nil, fmt.Errorf("%s: database %s does not exist (any more)", label, db)
			}
			start := time.Now()
			file := fileName(label+"-"+db, e.ext)
			for i := 2; files[file]; i++ {
				file = fileName(fmt.Sprintf("%s-%s_%d", label, db, i), e.ext)
			}
			files[file] = true
			n, sum, err := dumpSingle(ctx, c, svc.ContainerID, e, db, filepath.Join(tmp, file))
			if err != nil {
				return nil, fmt.Errorf("%s: dumping database %s: %w", label, db, err)
			}
			fmt.Fprintf(log, "dumped database %s of %s: %d bytes, sha256 %s\n", db, label, n, sum[:12])
			roles, rolesSum := dumpRoles(ctx, c, svc.ContainerID, e, db, tmp, strings.TrimSuffix(file, "."+e.ext)+".roles.sql", log)
			m.Dumps = append(m.Dumps, Dump{Service: label, Engine: svc.Database.Engine, Image: svc.Image, Container: svc.Container,
				File: file, Bytes: n, SHA256: sum, User: user, Stats: map[string]int64{db: count}, Database: db,
				Users: users[db], RolesFile: roles, RolesSHA256: rolesSum,
				Duration: time.Since(start).Round(time.Millisecond).String()})
		}
	}
	sort.Strings(m.Unselected)
	if len(m.Dumps) == 0 && len(m.Stopped) == 0 {
		return nil, errors.New("nothing to dump")
	}
	return m, commit(m, dir, tmp)
}
