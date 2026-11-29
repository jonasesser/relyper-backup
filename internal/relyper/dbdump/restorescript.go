// Relyper-owned: a restore script and notes written next to the dumps of an
// app and backed up with them, so a snapshot explains itself: after a plain
// `restic restore`, the databases can be loaded without Relyper Backup.
package dbdump

import (
	"fmt"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"sort"
	"strings"
)

// Names of the files written next to the dumps.
const (
	RestoreScriptName = "restore-databases.sh"
	RestoreNotesName  = "RESTORE.md"
)

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// RestoreScript returns a POSIX shell script that loads every dump of the
// manifest into a running container of the same image. Usage:
//
//	sh restore-databases.sh [--yes] [service=container ...]
//
// Without a mapping the original container names are used. Credentials are
// read inside the target container from its own environment, as for dumps.
func RestoreScript(m *Manifest) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("#!/bin/sh\n")
	w("# Relyper Backup: loads the database dumps of app %s (dumped %s)\n", m.App, m.CreatedAt.Format("2006-01-02 15:04 MST"))
	w("# into running containers. It REPLACES the content of those databases.\n")
	w("# Usage: sh %s [--yes] [--service=service ...] [--database=service/name] [service=container ...]\n", RestoreScriptName)
	w("# --service limits the script to the dumps of the named services.\n")
	w("# Without --database every dump replaces its whole database instance\n")
	w("# (all databases in it). --database=service/name loads one database of a\n")
	w("# shared instance and leaves the others alone.\n")
	w("# Start the database containers first (same images as listed below).\n")
	w("set -eu\n")
	w("cd \"$(dirname \"$0\")\"\n")
	w("yes=0\nmap=\"\"\nonly=\"\"\nsvcs=\"\"\ndone_only=0\n")
	w("for a in \"$@\"; do case \"$a\" in --yes) yes=1 ;; --database=*) only=\"${a#--database=}\" ;; --service=*) svcs=\"$svcs ${a#--service=}\" ;; *=*) map=\"$map $a\" ;; *) echo \"unknown argument: $a\" >&2; exit 2 ;; esac; done\n")
	w("want() { [ -z \"$svcs\" ] && return 0; for x in $svcs; do [ \"$x\" = \"$1\" ] && return 0; done; return 1; }\n")
	w("target() { for m in $map; do [ \"${m%%%%=*}\" = \"$1\" ] && { echo \"${m#*=}\"; return; }; done; echo \"$2\"; }\n")
	w("confirm() { [ \"$yes\" = 1 ] && return 0; printf '%%s [y/N] ' \"$1\"; read -r r; [ \"$r\" = y ] || [ \"$r\" = Y ]; }\n")
	w("command -v docker >/dev/null || { echo 'docker is required' >&2; exit 1; }\n\n")
	for _, d := range m.Dumps {
		if d.Engine == discovery.EngineSQLite {
			sqliteStep(w, d)
			continue
		}
		e, ok := engines[d.Engine]
		if !ok {
			continue
		}
		w("# %s: %s, image %s, file %s, sha256 %s\n", d.Service, d.Engine, d.Image, d.File, d.SHA256)
		w("if want %s; then\n", shQuote(d.Service))
		w("c=$(target %s %s)\n", shQuote(d.Service), shQuote(d.Container))
		if e.importDB != "" && len(d.Databases) > 0 {
			w("if [ -n \"$only\" ]; then case \"$only\" in\n")
			for _, db := range d.Databases {
				w("  %s)\n", shQuote(d.Service+"/"+db.Name))
				w("    if [ -n \"$(command -v sha256sum)\" ]; then echo %s | sha256sum -c - >/dev/null || { echo %s >&2; exit 1; }; fi\n",
					shQuote(db.SHA256+"  "+db.File), shQuote(db.File+": checksum mismatch, the dump is damaged"))
				w("    if confirm %s\"$c\"%s; then\n", shQuote("Replace only database "+db.Name+" of "+d.Service+" with "+db.File+" in container "), shQuote("?"))
				rolesStep(w, e, db.RolesFile, db.RolesSHA256, "      ")
				w("      docker exec -i -e RELYPER_DB=%s \"$c\" sh -c %s < %s\n", shQuote(db.Name), shQuote(e.importDB), shQuote(db.File))
				w("      echo %s\"$c\"\n    fi\n    done_only=1 ;;\n", shQuote(d.Service+"/"+db.Name+": loaded into "))
			}
			w("esac; fi\n")
		}
		if d.Database != "" && e.importDB != "" {
			// A single-database dump answers --database=service/name too.
			w("if [ \"$only\" = %s ]; then\n", shQuote(d.Service+"/"+d.Database))
			w("  if [ -n \"$(command -v sha256sum)\" ]; then echo %s | sha256sum -c - >/dev/null || { echo %s >&2; exit 1; }; fi\n",
				shQuote(d.SHA256+"  "+d.File), shQuote(d.File+": checksum mismatch, the dump is damaged"))
			w("  if confirm %s\"$c\"%s; then\n", shQuote("Replace only database "+d.Database+" of "+d.Service+" with "+d.File+" in container "), shQuote("?"))
			rolesStep(w, e, d.RolesFile, d.RolesSHA256, "    ")
			w("    docker exec -i -e RELYPER_DB=%s \"$c\" sh -c %s < %s\n", shQuote(d.Database), shQuote(e.importDB), shQuote(d.File))
			w("    echo %s\"$c\"\n  fi\n  done_only=1\nfi\n", shQuote(d.Service+"/"+d.Database+": loaded into "))
		}
		w("if [ -z \"$only\" ]; then\n")
		w("if [ -n \"$(command -v sha256sum)\" ]; then echo %s | sha256sum -c - >/dev/null || { echo %s >&2; exit 1; }; fi\n",
			shQuote(d.SHA256+"  "+d.File), shQuote(d.File+": checksum mismatch, the dump is damaged"))
		if len(d.Databases) > 0 {
			var names []string
			for _, db := range d.Databases {
				names = append(names, db.Name)
			}
			w("echo %s\n", shQuote(fmt.Sprintf("Note: %s holds %d databases (%s). The next step replaces ALL of them. To load one, use --database=%s/<name>.", d.Service, len(names), strings.Join(names, ", "), d.Service)))
		}
		if d.Database != "" && e.importDB != "" {
			w("if confirm %s\"$c\"%s; then\n", shQuote("Replace only database "+d.Database+" ("+d.Engine+") with "+d.File+" in container "), shQuote("?"))
			rolesStep(w, e, d.RolesFile, d.RolesSHA256, "  ")
			w("  docker exec -i -e RELYPER_DB=%s \"$c\" sh -c %s < %s\n", shQuote(d.Database), shQuote(e.importDB), shQuote(d.File))
			w("  echo %s\"$c\"\nfi\n", shQuote(d.Service+"/"+d.Database+": loaded into "))
		} else if e.importStdin != "" {
			w("if confirm \"Replace the %s databases in container $c with %s?\"; then\n", d.Engine, d.File)
			w("  docker exec -i \"$c\" sh -c %s < %s\n", shQuote(e.importStdin), shQuote(d.File))
			w("  echo \"%s: loaded into $c\"\nfi\n", d.Service)
		} else if e.restoreBeforeStart != "" {
			w("if confirm \"Replace the data of %s in container $c with %s (the container is restarted)?\"; then\n", d.Engine, d.File)
			w("  docker stop \"$c\" >/dev/null\n")
			w("  docker cp %s \"$c\":%s/dump.rdb\n", shQuote(d.File), e.restoreBeforeStart)
			w("  docker start \"$c\" >/dev/null\n")
			w("  echo \"%s: copied into $c and restarted (if Redis uses appendonly, disable it for the first start)\"\nfi\n", d.Service)
		}
		w("fi\nfi\n\n")
	}
	w("if [ -n \"$only\" ] && [ \"$done_only\" = 0 ]; then echo \"no single-database dump named $only; see %s\" >&2; exit 2; fi\n", RestoreNotesName)
	w("echo 'Done. Compare the content with the expected counts in %s.'\n", RestoreNotesName)
	return b.String()
}

// RestoreNotes returns human-readable notes for the dumps.
func RestoreNotes(m *Manifest) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("# Database dumps of %s\n\n", m.App)
	w("Dumped %s by Relyper Backup. These files are consistent dumps made with the databases' own tools; ", m.CreatedAt.Format("2006-01-02 15:04 MST"))
	w("they contain no passwords of Relyper Backup (database credentials stay in the containers' environment).\n\n")
	if len(m.Selection) > 0 {
		w("This is a database plan with chosen databases. Single databases (column Database) hold only that database: ")
		w("their users are saved next to them with password hashes and rights (file *.roles.sql; MongoDB: inside the dump) ")
		w("and created by the restore script when they are missing on the target server.\n\n")
	}
	if len(m.Unselected) > 0 {
		w("Not in this plan (other databases on the same servers): %s\n\n", strings.Join(m.Unselected, ", "))
	}
	w("| Service | Database | Engine | Image | File | Users | Expected content |\n|---|---|---|---|---|---|---|\n")
	for _, d := range m.Dumps {
		var parts []string
		for _, k := range sortedKeys(d.Stats) {
			parts = append(parts, fmt.Sprintf("%s: %d", k, d.Stats[k]))
		}
		db := d.Database
		if db == "" {
			db = "all"
		}
		w("| %s | %s | %s | `%s` | `%s` | %s | %s |\n", d.Service, db, d.Engine, d.Image, d.File, strings.Join(d.Users, ", "), strings.Join(parts, ", "))
	}
	w("\n## Restore\n\n")
	w("1. Start the database containers with the same images (from the app's compose file or deployment), with the same credentials in their environment.\n")
	w("2. Run `sh %s` in this directory on the Docker host. It asks before replacing each database; `--yes` skips the questions. ", RestoreScriptName)
	w("Use `service=container` arguments when the new containers have other names.\n")
	w("3. Compare the content with the table above, then start the rest of the app.\n\n")
	single := false
	for _, d := range m.Dumps {
		if len(d.Databases) > 0 {
			if !single {
				w("## Single databases of a shared server\n\n")
				w("Without options the script replaces each database server as a whole, with all its databases. Each database is also dumped on its own; load one without touching the others:\n\n")
				single = true
			}
			for _, db := range d.Databases {
				w("- `sh %s --database=%s/%s` (file `%s`)\n", RestoreScriptName, d.Service, db.Name, db.File)
			}
		}
	}
	if single {
		w("\n")
	}
	for _, d := range m.Dumps {
		if d.Engine == discovery.EngineSQLite {
			w("SQLite databases are consistent copies (VACUUM INTO, integrity checked). Stop the app, then `sh %s --database=<service>/<path>` copies one back to its file on the Docker host; `<service>/<path>=<file>` writes it elsewhere. By hand: stop the app, delete `<file>-wal` and `<file>-shm`, copy the file over the database.\n\n", RestoreScriptName)
			break
		}
	}
	w("Manual commands per engine: PostgreSQL `psql -U <user> -d postgres < file.sql`; MySQL/MariaDB `mysql -u root -p < file.sql`; ")
	w("MongoDB `mongorestore --archive=file.archive.gz --gzip --drop`; Redis: stop it, copy the file to `/data/dump.rdb`, start it.\n")
	return b.String()
}

// sqliteStep copies an SQLite database back to its file on the Docker host
// (or to the path given as service/path=new-path). The app must be stopped:
// the file is replaced in place (owner and mode stay) and its old WAL and
// shared-memory files are removed.
func sqliteStep(w func(string, ...any), d Dump) {
	key := d.Service + "/" + d.Database
	w("# %s: SQLite %s, file %s, sha256 %s, host path %s\n", d.Service, d.Database, d.File, d.SHA256, d.Path)
	w("if want %s && { [ -z \"$only\" ] || [ \"$only\" = %s ]; }; then\n", shQuote(d.Service), shQuote(key))
	w("if [ -n \"$(command -v sha256sum)\" ]; then echo %s | sha256sum -c - >/dev/null || { echo %s >&2; exit 1; }; fi\n",
		shQuote(d.SHA256+"  "+d.File), shQuote(d.File+": checksum mismatch, the copy is damaged"))
	w("t=$(target %s %s)\n", shQuote(key), shQuote(d.Path))
	w("if confirm \"Replace SQLite database $t with %s? Stop the app first.\"; then\n", d.File)
	w("  mkdir -p \"$(dirname \"$t\")\"\n")
	w("  rm -f \"$t-wal\" \"$t-shm\" \"$t-journal\"\n")
	w("  cat %s > \"$t\"\n", shQuote(d.File))
	w("  echo \"%s: copied to $t\"\nfi\n", key)
	w("[ -n \"$only\" ] && done_only=1\nfi\n\n")
}

// rolesStep creates the database's users that are missing on the target
// server (existing users get the saved password hash and rights again).
func rolesStep(w func(string, ...any), e engine, file, sum, indent string) {
	if file == "" || e.importRoles == "" {
		return
	}
	w("%sif [ -n \"$(command -v sha256sum)\" ]; then echo %s | sha256sum -c - >/dev/null || { echo %s >&2; exit 1; }; fi\n", indent,
		shQuote(sum+"  "+file), shQuote(file+": checksum mismatch, the file is damaged"))
	w("%sdocker exec -i \"$c\" sh -c %s < %s\n", indent, shQuote(e.importRoles), shQuote(file))
}

func sortedKeys(m map[string]int64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
