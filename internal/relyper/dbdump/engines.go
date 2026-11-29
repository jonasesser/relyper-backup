// Package dbdump is Relyper-owned: consistent database dumps with the
// databases' own tools, run inside the database container through the
// Docker API, and verification of a dump by restoring it into a throwaway
// container.
//
// Credentials never pass through Relyper Backup: the dump commands run in a
// shell inside the database container and read the container's own
// environment variables (and *_FILE secrets) there.
package dbdump

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// engine describes how to dump, restore and inspect one database engine.
type engine struct {
	ext string
	// dump writes the dump to stdout.
	dump string
	// stats prints "name<TAB>count" lines describing the content.
	stats string
	// sizes prints "name<TAB>bytes" lines: the size of each database in
	// the server ("*" for the whole server when the engine has no
	// per-database size, Redis).
	sizes string
	// ready exits 0 when a fresh verification container accepts connections.
	ready string
	// restore loads /tmp/relyper-restore/<file> into a fresh container.
	restore string
	// verifyEnv returns the environment of a fresh verification container.
	verifyEnv func(password, user string) []string
	// restoreBeforeStart: the dump file is copied before the container
	// starts (Redis loads dump.rdb at startup).
	restoreBeforeStart string
	// importStdin loads the dump from stdin into a running container of the
	// same image (used by the restore script written next to the dumps).
	// Empty for engines restored by copying a file (Redis).
	importStdin string
	// dumpDB writes a dump of the single database named in $RELYPER_DB to
	// stdout; importDB loads such a dump from stdin into that database
	// only, leaving the other databases of the instance alone. Empty for
	// engines without per-database dumps (Redis).
	dumpDB   string
	importDB string
	// users prints "database<TAB>user" lines: the users with access to
	// each database (owner and grants). Empty for Redis.
	users string
	// rolesDB writes the users of the database in $RELYPER_DB with their
	// password hashes and rights as SQL that creates missing users (for a
	// dump of that database on its own). Empty when the dump itself holds
	// them (MongoDB) or the engine has none.
	rolesDB string
	// importRoles loads such SQL from stdin.
	importRoles string
	// restoreDB loads /tmp/relyper-restore/<file>, a dump made by dumpDB,
	// into the database named in $RELYPER_DB of a fresh container. Empty
	// when restore handles such dumps too (they create their database).
	restoreDB string
	// skipDB names databases that are never dumped on their own.
	skipDB []string
}

// readSecret expands VAR or VAR_FILE inside the container.
func readSecret(names ...string) string {
	// The first non-empty variable wins; the value stays in the container.
	var b strings.Builder
	b.WriteString(`__s=""; `)
	for _, n := range names {
		fmt.Fprintf(&b, `[ -z "$__s" ] && __s="${%s:-}"; [ -z "$__s" ] && [ -n "${%s_FILE:-}" ] && __s="$(cat "${%s_FILE}")"; `, n, n, n)
	}
	return b.String()
}

const pgUser = `__u="${POSTGRES_USER:-}"; [ -z "$__u" ] && [ -n "${POSTGRES_USER_FILE:-}" ] && __u="$(cat "$POSTGRES_USER_FILE")"; [ -z "$__u" ] && __u=postgres; `

var engines = map[string]engine{
	discovery.EnginePostgres: {
		ext:         "sql",
		dump:        readSecret("POSTGRES_PASSWORD") + pgUser + `PGPASSWORD="$__s" exec pg_dumpall -U "$__u" -h 127.0.0.1 2>/dev/null || PGPASSWORD="$__s" exec pg_dumpall -U "$__u"`,
		stats:       readSecret("POSTGRES_PASSWORD") + pgUser + `export PGPASSWORD="$__s"; for d in $(psql -U "$__u" -d postgres -At -c "select datname from pg_database where not datistemplate order by 1"); do printf '%s\t%s\n' "$d" "$(psql -U "$__u" -d "$d" -At -c "select count(*) from information_schema.tables where table_schema not in ('pg_catalog','information_schema')")"; done`,
		sizes:       readSecret("POSTGRES_PASSWORD") + pgUser + `export PGPASSWORD="$__s"; for d in $(psql -U "$__u" -d postgres -At -c "select datname from pg_database where not datistemplate order by 1"); do printf '%s\t%s\n' "$d" "$(psql -U "$__u" -d "$d" -At -c "select coalesce(sum(pg_total_relation_size(c.oid)),0) from pg_class c join pg_namespace n on n.oid=c.relnamespace where c.relkind in ('r','m') and n.nspname not in ('pg_catalog','information_schema') and n.nspname not like 'pg_toast%'")"; done`,
		ready:       pgUser + `pg_isready -q -h 127.0.0.1 -U "$__u"`,
		restore:     pgUser + `psql -q -U "$__u" -d postgres -f /tmp/relyper-restore/dump.sql >/tmp/relyper-restore/restore.log 2>&1; grep -E "^(psql:.*)?FATAL" /tmp/relyper-restore/restore.log && exit 1; exit 0`,
		importStdin: readSecret("POSTGRES_PASSWORD") + pgUser + `PGPASSWORD="$__s" psql -q -U "$__u" -d postgres`,
		dumpDB:      readSecret("POSTGRES_PASSWORD") + pgUser + `PGPASSWORD="$__s" exec pg_dump -U "$__u" -h 127.0.0.1 --clean --if-exists -d "$RELYPER_DB" 2>/dev/null || PGPASSWORD="$__s" exec pg_dump -U "$__u" --clean --if-exists -d "$RELYPER_DB"`,
		importDB:    readSecret("POSTGRES_PASSWORD") + pgUser + `export PGPASSWORD="$__s"; createdb -U "$__u" "$RELYPER_DB" 2>/dev/null; exec psql -q -U "$__u" -d "$RELYPER_DB"`,
		users:       readSecret("POSTGRES_PASSWORD") + pgUser + `export PGPASSWORD="$__s"; for d in $(psql -U "$__u" -d postgres -At -c "select datname from pg_database where not datistemplate order by 1"); do for r in $(psql -U "$__u" -d "$d" -At -c "select rolname from pg_roles where oid in (select oid from pg_roles where oid in (select datdba from pg_database where datname = current_database() union select (aclexplode(datacl)).grantee from pg_database where datname = current_database() union select c.relowner from pg_class c join pg_namespace n on n.oid = c.relnamespace where n.nspname not in ('pg_catalog','information_schema') and n.nspname not like 'pg_toast%')) order by 1"); do printf '%s\t%s\n' "$d" "$r"; done; done`,
		rolesDB:     readSecret("POSTGRES_PASSWORD") + pgUser + `PGPASSWORD="$__s" exec psql -U "$__u" -d "$RELYPER_DB" -At -c "select format(E'DO \$r\$BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = %L) THEN CREATE ROLE %I; END IF; END\$r\$;\nALTER ROLE %I WITH %s %s PASSWORD %L;', rolname, rolname, rolname, case when rolcanlogin then 'LOGIN' else 'NOLOGIN' end, case when rolcreatedb then 'CREATEDB' else 'NOCREATEDB' end, rolpassword) from pg_authid where not rolsuper and oid in (select oid from pg_roles where oid in (select datdba from pg_database where datname = current_database() union select (aclexplode(datacl)).grantee from pg_database where datname = current_database() union select c.relowner from pg_class c join pg_namespace n on n.oid = c.relnamespace where n.nspname not in ('pg_catalog','information_schema') and n.nspname not like 'pg_toast%')) order by rolname"`,
		importRoles: readSecret("POSTGRES_PASSWORD") + pgUser + `PGPASSWORD="$__s" exec psql -q -U "$__u" -d postgres`,
		restoreDB:   pgUser + `createdb -U "$__u" "$RELYPER_DB" 2>/dev/null; psql -q -U "$__u" -d "$RELYPER_DB" -f /tmp/relyper-restore/dump.sql >/tmp/relyper-restore/restore.log 2>&1; grep -E "^(psql:.*)?FATAL" /tmp/relyper-restore/restore.log && exit 1; exit 0`,
		skipDB:      []string{"postgres"},
		verifyEnv: func(pw, user string) []string {
			env := []string{"POSTGRES_PASSWORD=" + pw}
			if user != "" {
				env = append(env, "POSTGRES_USER="+user)
			}
			return env
		},
	},
	discovery.EngineMySQL:   mysqlEngine(),
	discovery.EngineMariaDB: mysqlEngine(),
	discovery.EngineRedis: {
		ext:                "rdb",
		dump:               readSecret("REDIS_PASSWORD") + `[ -n "$__s" ] && export REDISCLI_AUTH="$__s"; f=/tmp/relyper-dump-$$.rdb; redis-cli --rdb "$f" >/dev/null 2>&1 || { echo "redis-cli --rdb failed" >&2; exit 1; }; cat "$f"; rm -f "$f"`,
		stats:              readSecret("REDIS_PASSWORD") + `[ -n "$__s" ] && export REDISCLI_AUTH="$__s"; redis-cli info keyspace | tr -d '\r' | grep '^db' | sed 's/:keys=/\t/; s/,.*//'`,
		sizes:              readSecret("REDIS_PASSWORD") + `[ -n "$__s" ] && export REDISCLI_AUTH="$__s"; redis-cli info memory | tr -d '\r' | awk -F: '/^used_memory:/{printf "*\t%s\n", $2}'`,
		ready:              `redis-cli ping | grep -q PONG`,
		restoreBeforeStart: "/data",
		verifyEnv:          func(string, string) []string { return nil },
	},
	discovery.EngineMongo: {
		ext:         "archive.gz",
		dump:        readSecret("MONGO_INITDB_ROOT_PASSWORD") + `__u="${MONGO_INITDB_ROOT_USERNAME:-}"; if [ -n "$__u" ]; then exec mongodump --quiet --archive --gzip --username "$__u" --password "$__s" --authenticationDatabase admin; else exec mongodump --quiet --archive --gzip; fi`,
		stats:       readSecret("MONGO_INITDB_ROOT_PASSWORD") + `__u="${MONGO_INITDB_ROOT_USERNAME:-}"; a=""; [ -n "$__u" ] && a="--username $__u --password $__s --authenticationDatabase admin"; mongosh --quiet $a --eval 'db.adminCommand({listDatabases:1}).databases.forEach(function(d){ if(["admin","config","local"].indexOf(d.name)<0){ print(d.name+"\t"+db.getSiblingDB(d.name).getCollectionNames().length) } })'`,
		sizes:       readSecret("MONGO_INITDB_ROOT_PASSWORD") + `__u="${MONGO_INITDB_ROOT_USERNAME:-}"; a=""; [ -n "$__u" ] && a="--username $__u --password $__s --authenticationDatabase admin"; mongosh --quiet $a --eval 'db.adminCommand({listDatabases:1}).databases.forEach(function(d){ if(["admin","config","local"].indexOf(d.name)<0){ print(d.name+"\t"+Number(d.sizeOnDisk)) } })'`,
		ready:       `mongosh --quiet --eval 'db.runCommand({ping:1}).ok' | grep -q 1`,
		restore:     `mongorestore --quiet --archive=/tmp/relyper-restore/dump.archive.gz --gzip --drop`,
		importStdin: readSecret("MONGO_INITDB_ROOT_PASSWORD") + `__u="${MONGO_INITDB_ROOT_USERNAME:-}"; if [ -n "$__u" ]; then exec mongorestore --quiet --archive --gzip --drop --username "$__u" --password "$__s" --authenticationDatabase admin; else exec mongorestore --quiet --archive --gzip --drop; fi`,
		users:       readSecret("MONGO_INITDB_ROOT_PASSWORD") + `__u="${MONGO_INITDB_ROOT_USERNAME:-}"; a=""; [ -n "$__u" ] && a="--username $__u --password $__s --authenticationDatabase admin"; mongosh --quiet $a --eval 'db.adminCommand({listDatabases:1}).databases.forEach(function(d){ if(["admin","config","local"].indexOf(d.name)<0){ (db.getSiblingDB(d.name).runCommand({usersInfo:1}).users||[]).forEach(function(u){ print(d.name+"\t"+u.user) }) } })'`,
		dumpDB:      readSecret("MONGO_INITDB_ROOT_PASSWORD") + `__u="${MONGO_INITDB_ROOT_USERNAME:-}"; if [ -n "$__u" ]; then exec mongodump --quiet --archive --gzip --db="$RELYPER_DB" --dumpDbUsersAndRoles --username "$__u" --password "$__s" --authenticationDatabase admin; else exec mongodump --quiet --archive --gzip --db="$RELYPER_DB"; fi`,
		importDB:    readSecret("MONGO_INITDB_ROOT_PASSWORD") + `__u="${MONGO_INITDB_ROOT_USERNAME:-}"; if [ -n "$__u" ]; then exec mongorestore --quiet --archive --gzip --drop --nsInclude="$RELYPER_DB.*" --restoreDbUsersAndRoles --db="$RELYPER_DB" --username "$__u" --password "$__s" --authenticationDatabase admin; else exec mongorestore --quiet --archive --gzip --drop --nsInclude="$RELYPER_DB.*"; fi`,
		verifyEnv: func(string, string) []string {
			return nil
		},
	},
}

func mysqlEngine() engine {
	pw := readSecret("MARIADB_ROOT_PASSWORD", "MYSQL_ROOT_PASSWORD")
	user := `__mu=root; __mp="$__s"; if [ -z "$__mp" ]; then __mu="${MARIADB_USER:-${MYSQL_USER:-root}}"; __mp="${MARIADB_PASSWORD:-${MYSQL_PASSWORD:-}}"; fi; `
	tool := `__d=$(command -v mariadb-dump || command -v mysqldump); __c=$(command -v mariadb || command -v mysql); `
	return engine{
		ext:         "sql",
		dump:        pw + user + tool + `__db="${MARIADB_DATABASE:-${MYSQL_DATABASE:-}}"; if [ "$__mu" = root ]; then MYSQL_PWD="$__mp" exec "$__d" -u root --all-databases --single-transaction --routines --events --triggers --hex-blob; else MYSQL_PWD="$__mp" exec "$__d" -u "$__mu" --databases "$__db" --single-transaction --routines --triggers --hex-blob --no-tablespaces; fi`,
		stats:       pw + user + tool + `MYSQL_PWD="$__mp" "$__c" -u "$__mu" -N -B -e "select s.schema_name, count(t.table_name) from information_schema.schemata s left join information_schema.tables t on t.table_schema=s.schema_name where s.schema_name not in ('mysql','information_schema','performance_schema','sys') group by s.schema_name order by 1"`,
		sizes:       pw + user + tool + `MYSQL_PWD="$__mp" "$__c" -u "$__mu" -N -B -e "select s.schema_name, coalesce(sum(t.data_length+t.index_length),0) from information_schema.schemata s left join information_schema.tables t on t.table_schema=s.schema_name where s.schema_name not in ('mysql','information_schema','performance_schema','sys') group by s.schema_name order by 1"`,
		ready:       pw + tool + `MYSQL_PWD="$__s" "$__c" -u root --protocol=tcp -h 127.0.0.1 -N -B -e "select 1" >/dev/null 2>&1`,
		restore:     pw + tool + `MYSQL_PWD="$__s" "$__c" -u root --protocol=tcp -h 127.0.0.1 < /tmp/relyper-restore/dump.sql`,
		importStdin: pw + user + tool + `MYSQL_PWD="$__mp" exec "$__c" -u "$__mu"`,
		dumpDB:      pw + user + tool + `__e=""; [ "$__mu" = root ] && __e=--events; MYSQL_PWD="$__mp" exec "$__d" -u "$__mu" --databases "$RELYPER_DB" --single-transaction --routines $__e --triggers --hex-blob --no-tablespaces`,
		importDB:    pw + user + tool + `MYSQL_PWD="$__mp" exec "$__c" -u "$__mu"`,
		users:       pw + user + tool + `MYSQL_PWD="$__mp" "$__c" -u "$__mu" -N -B -e "select db, concat(user,'@',host) from mysql.db order by 1,2"`,
		// The name is checked by ValidDatabaseName (no quotes) before it gets here.
		rolesDB:     pw + user + tool + `export MYSQL_PWD="$__mp"; "$__c" -u "$__mu" -N -B -e "select concat(quote(user),'@',quote(host)) from mysql.db where db = '$RELYPER_DB'" | while read -r u; do { "$__c" -u "$__mu" -N -B -r -e "set session print_identified_with_as_hex = 1; show create user $u" 2>/dev/null || "$__c" -u "$__mu" -N -B -r -e "show create user $u"; } | sed 's/^CREATE USER /CREATE USER IF NOT EXISTS /; s/$/;/'; "$__c" -u "$__mu" -N -B -r -e "show grants for $u" | sed 's/$/;/'; done`,
		importRoles: pw + user + tool + `MYSQL_PWD="$__mp" exec "$__c" -u "$__mu"`,
		verifyEnv: func(pw, _ string) []string {
			return []string{"MARIADB_ROOT_PASSWORD=" + pw, "MYSQL_ROOT_PASSWORD=" + pw}
		},
	}
}

// parseStats reads "name<TAB>count" lines.
func parseStats(out string) map[string]int64 {
	m := map[string]int64{}
	for _, line := range strings.Split(out, "\n") {
		name, n, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		if err != nil {
			continue
		}
		m[strings.TrimSpace(name)] = v
	}
	return m
}

// compareStats checks that everything in want exists in got with the same
// count. Extra entries in got (e.g. the default database) are fine.
func compareStats(want, got map[string]int64) []string {
	var problems []string
	names := make([]string, 0, len(want))
	for n := range want {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		g, ok := got[n]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s missing after restore", n))
		case g != want[n]:
			problems = append(problems, fmt.Sprintf("%s: %d after restore, %d at dump time", n, g, want[n]))
		}
	}
	return problems
}

// Fixed commands that are not part of an engine entry.
const (
	pgUserPrint       = pgUser + `printf %s "$__u"`
	restoreDir        = "/tmp/relyper-restore"
	prepareRestoreDir = "mkdir -p " + restoreDir + " && chmod 777 " + restoreDir
)

// ExecPolicy lists everything Relyper Backup does inside containers for one
// database engine. The Docker guard (internal/relyper/dockerguard) allows
// exactly these commands and nothing else, so a compromised Relyper Backup
// cannot run arbitrary commands through it.
type ExecPolicy struct {
	// Source are the scripts run with "sh -c" in the running database
	// container (statistics and the dump itself). They take no
	// environment variables from Relyper Backup.
	Source []string
	// Verify are the scripts run in a verification container.
	Verify []string
	// VerifyExecEnv are the variable names Relyper Backup may pass to
	// scripts in a verification container; values are random hex
	// passwords (VerifyPasswordLen characters).
	VerifyExecEnv []string
	// CreateEnv are the variable names of a new verification container;
	// values are random hex passwords, except UserEnv.
	CreateEnv []string
	// UserEnv is the variable holding the database user name recorded at
	// dump time (PostgreSQL), or "".
	UserEnv string
	// ArchiveDirs are the directories a dump may be copied to in a
	// verification container.
	ArchiveDirs []string
	// DatabaseScripts are the Source and Verify scripts that dump or
	// restore one database. They take exactly one variable, DatabaseEnv,
	// holding a database name that passes ValidDatabaseName.
	DatabaseScripts []string
}

// DatabaseEnv is the variable naming the single database of a per-database
// dump or restore. The name never goes into a script.
const DatabaseEnv = "RELYPER_DB"

var databaseNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,127}$`)

// ValidDatabaseName reports whether a database name can be dumped on its
// own. Names with other characters (and names starting with "-", which a
// tool could read as an option) are only in the dump of the whole server.
func ValidDatabaseName(name string) bool { return databaseNameRe.MatchString(name) }

// VerifyPasswordLen is the length of the random verification passwords.
const VerifyPasswordLen = 32

// PolicyFingerprint identifies the exec policies of all engines. The Docker
// guard reports it, so Relyper Backup can tell when the guard was built from
// another version and will refuse scripts it does not know.
func PolicyFingerprint() string {
	names := make([]string, 0, len(engines))
	for n := range engines {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		p, _ := Policy(n)
		b, _ := json.Marshal(p)
		fmt.Fprintf(h, "%s\x00%s\x00", n, b)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Policy returns the exec policy of an engine.
func Policy(engineName string) (ExecPolicy, bool) {
	e, ok := engines[engineName]
	if !ok {
		return ExecPolicy{}, false
	}
	p := ExecPolicy{
		Source:        []string{e.stats, e.sizes, e.dump},
		Verify:        []string{e.ready, e.stats},
		VerifyExecEnv: []string{"MARIADB_ROOT_PASSWORD"}, // waitReady passes it for every engine
	}
	if e.users != "" {
		p.Source = append(p.Source, e.users)
	}
	if e.dumpDB != "" {
		p.Source = append(p.Source, e.dumpDB)
		p.DatabaseScripts = append(p.DatabaseScripts, e.dumpDB)
	}
	if e.rolesDB != "" {
		p.Source = append(p.Source, e.rolesDB)
		p.DatabaseScripts = append(p.DatabaseScripts, e.rolesDB)
	}
	if e.restoreDB != "" {
		p.Verify = append(p.Verify, e.restoreDB)
		p.DatabaseScripts = append(p.DatabaseScripts, e.restoreDB)
	}
	if engineName == discovery.EnginePostgres {
		p.Source = append(p.Source, pgUserPrint)
		p.UserEnv = "POSTGRES_USER"
	}
	if e.restoreBeforeStart != "" {
		p.ArchiveDirs = []string{e.restoreBeforeStart}
	} else {
		p.Verify = append(p.Verify, prepareRestoreDir, e.restore)
		p.ArchiveDirs = []string{restoreDir}
	}
	// Derive the variable names from the functions that build them, so the
	// policy cannot drift from what Verify sends.
	pw := strings.Repeat("0", VerifyPasswordLen)
	for _, kv := range e.verifyEnv(pw, "") {
		k, _, _ := strings.Cut(kv, "=")
		p.CreateEnv = append(p.CreateEnv, k)
	}
	for _, kv := range verifyExecEnv(engineName, pw) {
		k, _, _ := strings.Cut(kv, "=")
		if k != "MARIADB_ROOT_PASSWORD" {
			p.VerifyExecEnv = append(p.VerifyExecEnv, k)
		}
	}
	return p, true
}
