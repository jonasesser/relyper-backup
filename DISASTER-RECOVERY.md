# Disaster recovery

This document covers recovery with and without Relyper Backup. For Docker
apps, the Infrastructure page (or the MCP tool `get_recovery_report`)
produces a recovery report for your actual setup: repositories, apps, images,
data paths, test results and the restore commands. Download it regularly and
keep it next to the repository password, outside the protected host.

## The one rule

**Keep the repository password and the storage credentials outside the
protected host.** Every Relyper Backup repository is a standard restic
repository encrypted with its password. If the server is lost together with
the only copy of that password, the backups cannot be decrypted by anyone.

Store, for every repository, in a password manager or on paper in a safe
place:

- repository URI (e.g. `sftp:user@host:/path/restic`)
- repository password
- storage credentials (SFTP user and private key, S3 access keys, …)
- for SFTP: the server's host key fingerprint (`SHA256:…`)

An offline copy of `/config/config.json` and `/config/.backrest-ssh/`
contains all of this, but it is a single file with all secrets in plaintext –
protect it accordingly.

## Scenario 1: restore single files with the web UI

1. Repositories → select the repository → Snapshots.
2. Open a snapshot, browse to the file or directory, choose Restore.
3. Restore into `/restore` (the staging mount), check the result, then copy
   it into place on the host deliberately.

Do not restore directly over production paths; production should not be
mounted writable in the first place.

## Scenario 2: the host or the container is gone

Relyper Backup is not needed to restore. Use the plain restic CLI on any
machine (restic 0.19.x or newer, https://restic.net):

```bash
export RESTIC_REPOSITORY='sftp:backup-user@storage.example.com:/restic'
export RESTIC_PASSWORD='…'                  # from your password manager
# SFTP: use the stored private key and verify the host key yourself
export RESTIC_SFTP_ARGS='-i /path/to/id_ed25519 -oUserKnownHostsFile=/path/to/known_hosts'

restic -o sftp.args="$RESTIC_SFTP_ARGS" snapshots
restic -o sftp.args="$RESTIC_SFTP_ARGS" restore latest --target /srv/restore
# only one directory, from a specific snapshot:
restic -o sftp.args="$RESTIC_SFTP_ARGS" restore 1a2b3c4d --target /srv/restore --include /sources/srv/app
```

Before connecting from a new machine, put the server's host key into the
`known_hosts` file you pass, and compare its fingerprint with the one you
stored (`ssh-keygen -lf known_hosts`).

Paths inside snapshots are container paths (e.g. `/sources/srv/...`), not
host paths. Map them back using your compose file.

FTP repositories (`rclone:<remote>:<path>`): some FTP servers fail when
restic reads a part of a pack file, while whole files download fine.
Copy the repository to a local disk with rclone first (whole files, the
same `RCLONE_CONFIG_<REMOTE>_*` settings as in Relyper Backup) and restore
from the copy:

```bash
rclone copy relyperftp:relyper-backup /srv/restic-copy --transfers 2
restic -r /srv/restic-copy restore latest --target /srv/restore
```

This was verified during development: a backup made by the Relyper Backup
image to an OpenSSH SFTP server was restored with the plain restic CLI and was
byte-identical to the source (#13).

### Recovery bootstrap script

`scripts/relyper-recover.sh` (in the image as `relyper-recover`) wraps the
plain restic CLI for this case. It needs only restic and a POSIX shell:

```bash
export RESTIC_REPOSITORY=sftp:user@host:/backups/relyper
export RESTIC_PASSWORD=...                 # or RESTIC_PASSWORD_FILE
sh relyper-recover.sh plans                # plans and their latest snapshots
sh relyper-recover.sh report               # recovery report from the newest snapshot
sh relyper-recover.sh restore <plan> /srv/restore [snapshot]
```

A restore only goes into an empty directory. The script then points to the
database restore notes and script found in the restored data.

### Every app snapshot explains itself

Next to the database dumps of an app, each snapshot contains:

- `RESTORE.md`: images, files, checksums and the expected content (tables,
  rows, keys) of each dump, plus manual commands per engine.
- `restore-databases.sh`: loads every dump into a running container of the
  same image (`sh restore-databases.sh [--yes] [service=container ...]`).
  It checks the checksum first and asks before replacing each database.
  A database server with several databases is also dumped per database:
  `--database=<service>/<name>` loads one of them without touching the
  others (for servers shared by several apps).
- `_inventory/recovery-report.md`: services, images, host paths, restore
  order and network dependencies of the app.

So a plain `restic restore` is enough to bring an app back without Relyper
Backup.

## Scenario 3: rebuild Relyper Backup on a new host

1. Deploy the image as described in `DEPLOYMENT.md`.
2. Either restore your offline copy of `/config` into the new `/config`
   volume before the first start (plans, repositories, users and SSH keys are
   then back), or start fresh and add the existing repositories again in the
   UI with their existing passwords. The SFTP connection test reports
   "existing restic repository found".
3. Keep the same container hostname if you want new snapshots to continue the
   old plan history (restic records the hostname).
4. Operation history (`/data`) is not needed; snapshots are read from the
   repository again ("Index snapshots").

## Scenario 4: guided restore of an app (Infrastructure page)

On the Infrastructure page, an app with a plan has **Restore…**:

1. **Stage**: restores the latest snapshot of the app's plan into a new
   directory below `RELYPER_RESTORE_DIR` (default `/restore`), never on top
   of live data. Read-only users cannot start it.
2. **Runbook**: shows the exact commands for the Docker host in the right
   order: stop the app, copy the staged data back to its host paths, start
   the databases first, load the dumps with `restore-databases.sh`, then
   start the other services after the services they depend on.
   The databases in the dumps (of the app's plan and of database plans
   that hold its databases) are listed with their users; unticking some
   limits the load step to the others. A single database is loaded on its
   own, with its users (password hashes and rights), and the other
   databases of its server stay as they are.

Replacing production data stays a manual step on the Docker host: it needs
the app stopped and a person who checked the staged data. The MCP tool
`get_app_recovery_guide` returns the same runbook.

## Scenario 5: the whole Easypanel server is lost

This rebuilds an Easypanel server from the snapshots with the plain restic
CLI; Relyper Backup is not needed until the end. It needs plans for the
**Easypanel** card (Easypanel's settings: environment variables, domains,
ports, Traefik routes and certificates) and for every app (its Easypanel
service folder, volumes and database dumps). With the recommended mounts
(`/var/lib/docker/volumes` and `/etc/easypanel` at the same paths, see
`DEPLOYMENT.md`) the paths in the snapshots are the host paths. This order
follows Easypanel's documented layout but has not yet been rehearsed end to
end on a real Easypanel server; rehearse it on a spare server.

1. **New server**: same CPU architecture, Docker installed, then Easypanel
   installed as usual (`curl -sSL https://get.easypanel.io | sh`), ideally
   the same version as before. Do not create projects.
2. **Stop the panel** so it does not overwrite its settings while you
   restore: `docker service scale easypanel=0`.
3. **Fetch restic and the recovery script** and list what you have:
   `sh relyper-recover.sh plans` and `sh relyper-recover.sh report` (the
   report names every app, its volumes, domains and restore order).
4. **Restore Easypanel's settings** from the Easypanel plan into an empty
   directory, then copy them over the fresh ones:
   `sh relyper-recover.sh restore <easypanel-plan> /srv/restore/easypanel`,
   then `cp -a /srv/restore/easypanel/etc/easypanel/. /etc/easypanel/`
   (everything except `projects/`, which comes from the app plans).
5. **Restore each app** from its plan into its own empty directory, then
   copy back its service folder (`/etc/easypanel/projects/<project>/<service>`)
   and its volumes. Create a named volume first (`docker volume create
   <name>`) and copy into `/var/lib/docker/volumes/<name>/_data`.
6. **Start the panel**: `docker service scale easypanel=1`. Easypanel reads
   its restored settings; deploy the services from the panel (databases
   first). Easypanel rebuilds apps from source (`code/` or Git) or pulls
   their images.
7. **Load the database dumps** with the `restore-databases.sh` of each app
   snapshot (it checks checksums and asks before replacing a database).
   SQLite databases come back with their volume; the script can copy the
   consistent copy from the dump over it (`--database=<service>/<path>`,
   app stopped).
8. **DNS**: point the domains at the new server. Traefik's certificates are
   restored with the settings; new ones are issued if needed.
9. **Relyper Backup itself** last: deploy it (`DEPLOYMENT.md`), restore
   `/config` from its own plan or your offline copy, and check the
   Infrastructure page: every app should show protected again after the
   next backups.

The repository password and storage credentials must come from outside the
lost server (see "The one rule").

## Databases

Copying a live database directory does **not** produce a reliable backup.
An app backup plan (Infrastructure page → "Create backup plan", or
`create_app_backup_plan`) dumps PostgreSQL, MySQL, MariaDB, MongoDB and Redis
with their own tools right before every backup; a failed dump fails the
backup. The dumps of an app are in the snapshot under
`/data/relyper/dumps/<app>/`, together with `relyper-dumps.json` (engine,
image, checksum, expected tables/collections/keys).

Restoring a dump by hand, with the image listed in the manifest:

| Engine | File | Restore |
|---|---|---|
| PostgreSQL | `<service>.sql` (pg_dumpall) | `psql -U <user> -d postgres -f <service>.sql` |
| MySQL / MariaDB | `<service>.sql` | `mysql -u root -p < <service>.sql` (or `mariadb`) |
| MongoDB | `<service>.archive.gz` | `mongorestore --archive=<service>.archive.gz --gzip --drop` |
| Redis | `<service>.rdb` | stop Redis, copy the file to `/data/dump.rdb`, start Redis |

Relyper Backup tests this automatically: "Test database restore" (and the
automatic test of every new snapshot, at least every
`RELYPER_VERIFY_INTERVAL_DAYS`) restores the dumps from the
latest snapshot into a throwaway container without network and compares the
counts with the manifest. It never restores into a running production
database.

Databases that are not detected (other engines, SQLite files deeper than
four directory levels or more than 20 per volume) are backed up as files
only; stop the app or dump them from your own
hook if you need consistency.

## Docker secrets and other non-exportable credentials

Docker/Swarm secrets cannot be read back from a running system in a
recoverable way. Relyper Backup cannot restore them; keep their source values
in your password manager or deployment repository.

## Verifying recoverability

A successful backup is not proof that a restore works. Relyper Backup
checks, per app (Infrastructure page → Readiness):

- coverage: every data item is in a completed snapshot younger than
  `RELYPER_COVERAGE_MAX_AGE_HOURS` (48);
- database restore test (see above), at most 14 days old;
- file restore test: sample files restored from the latest snapshot into a
  temporary directory and compared by size;
- repository check (`restic check`) at most 35 days old;
- an off-site repository (not a local path).

Problems are sent to `RELYPER_NOTIFY_URLS` when they appear. In addition:

- schedule `restic check` for every repository (repository settings → check
  policy); consider "read data subset" from time to time;
- restore a sample regularly into `/restore` and compare it with the source;
- for SFTP storage, also confirm the provider quota is not close to full
  (the connection test shows free space when the server reports it).

The file restore test compares sizes, not contents; `restic check
--read-data-subset` covers the data itself.
