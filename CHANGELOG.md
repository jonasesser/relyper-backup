# Changelog

Relyper Backup changes. Upstream Backrest's changelog up to the version this
fork is based on is in the upstream repository:
https://github.com/garethgeorge/backrest/blob/v1.14.1/CHANGELOG.md

## Unreleased (based on Backrest v1.14.1)

### Fixed

- One dropped FTP connection no longer fails a whole prune or backup: the
  image now has rclone 1.76.1 instead of Alpine's 1.75, which kept using
  the dead connection. rclone 1.76 ignores the IP address in the server's
  PASV reply; servers that send data from another host need
  `RCLONE_CONFIG_<REMOTE>_TRUST_PASV_IP=true`.
- A failed scheduled prune is repeated after 6 hours, 1 day and 3 days
  instead of waiting for the next regular run, often a month later. The
  dashboard and the notification say what the failure means, and the
  dashboard shows the next attempt.
- The customer portal says so when the notification settings cannot be
  loaded, instead of showing "Loading…" forever.

### Added

- Notifications by e-mail with the same `SMTP_*` variables as other Relyper
  services and `RELYPER_NOTIFY_EMAIL` as recipient. The password needs no
  encoding, and the account also serves customer e-mails. Infrastructure >
  Notifications sends a test message and shows the mail server's answer; MCP
  tool `send_test_notification`. `RELYPER_NOTIFY_URLS` and `RELYPER_SMTP_*`
  keep working.
- Live transfer figures for running backups: upload speed, bytes that have
  reached the storage, restic's read speed, elapsed and remaining time. They
  show in the operation details, the plan cards on the dashboard, the
  operation list and the status bar, and update about once a second over
  the existing event stream. A warning appears when nothing has been sent
  for a minute. The upload is measured from the storage server's TCP
  acknowledgements (Linux), so a slow upload can be told from a hung one
  even while restic's own counters stand still. The stall watch (#127,
  #128) counts sent bytes as progress, so a slow but moving upload is no
  longer cancelled. (#130)
- A backup that makes no progress for 5 minutes is stopped and started
  again, 3 attempts in all (`RELYPER_BACKUP_STALL_MINUTES`, 0 = off). A
  hung upload used to wait forever and block every later backup. MCP
  `get_backup_status` reports plans whose scheduled run is more than an
  hour late as `overdue`. (#127, #128)
- Database restore tests on rclone repositories: the second try downloads
  the needed pack files as whole files and reads the dump from a local
  copy, for FTP servers that fail partial reads while whole files work.
  FTP repositories use this on the first try, and restores of FTP
  repositories (web UI, MCP, file restore tests) take the same way.
  (#115, #116, #117)
- Repository setting "Max. simultaneous connections" (FTP form, MCP
  `options.max_connections`), stored in the repository configuration. For
  FTP it limits rclone's FTP sessions (default 3 for new FTP
  repositories), so hosts with a per-user session limit no longer refuse
  reads while a restore test runs next to a backup. (#113)
- Every app shows where it comes from: the Git repository (URL without
  credentials, branch, commit with date and subject) it is built from, or
  the images of its services (tag, registry digest, build date; "built
  here" for images Easypanel builds on the host). On the app card, in the
  restore panel, in the disaster recovery report per app, in the app
  definitions in `_inventory/apps/` and over MCP (`discover_apps`, new
  `get_app_sources`, `get_app_recovery_guide`). Git data is read from
  `.git` without running git. Registry digests need the docker-guard of
  this version (it now allows reading `/images/<id>/json`); an older guard
  gives the image ID only. (#106)
- "No backup wanted" can be set on a single volume or bind mount of a
  service (Infrastructure page and MCP `set_no_backup_wanted`), not only on
  a whole app or database. Anonymous volumes get a new name when the
  container is recreated; mark them again then. (#92)
- Log and metrics data (mounts on log paths such as `/var/log/...`,
  `.../logs`, `*.log`, Docker's container logs, Loki and Prometheus data)
  count as "not needed" in the coverage and are no longer chosen by default
  in new app plans. The plan page shows what the plan backs up: apps,
  volumes with their container paths, databases, Easypanel folders, other
  paths and excludes (`GET /relyper/infra/plan-contents`). (#91)
- Infrastructure > Storage shows the total of all repositories on top.
  Every repository can get a storage limit (warning from 80 %, notification
  and dashboard entry; optionally new backups are refused at the limit,
  forget, prune, check and restore never are). Limits are kept in
  `relyper-limits.json` next to the configuration. (#90)
- Apps and single databases can be marked "No backup wanted": they no
  longer count as unprotected in the coverage, filters and dashboard
  (#83).
- "Backup now" says "scheduled" right away and no longer reports a lost
  connection (on phones: "Load failed") as a failed backup. (#81)
- The plan of Easypanel finds its files before every backup: services added
  in Easypanel later are backed up without changing the plan; entries left
  out stay out. Existing plans of Easypanel are changed automatically. (#79)
- Restore of an app: the databases in its dumps are listed with their users
  and can be chosen; the runbook then loads only those, single databases
  with their users. Also in the MCP tool `get_app_recovery_guide`. (#76)
- Customers without a recovery kit are warned: in the portal ("Needs
  attention"), on the Customers page and by a weekly e-mail. (#75)
- "Databases only" lists every database server with its databases (size,
  tables, users, apps that use them) and creates database plans from single
  databases or whole servers, freely grouped. Single databases are dumped
  with their users (password hashes and rights) and restored with them.
  Dumps of single databases now also work through the Docker guard. (#73)
- Recovery of an app also stages and loads the dumps of its database plans;
  `restore-databases.sh --service=` limits the script to chosen servers. (#74)
- "Databases only": databases can be put into shared plans (any number,
  named; the apps get the name as tag) next to plans of their own. (#72)
- Set up backups: "Databases only" creates one dump-only plan
  (`<plan>-db`) per app with a database server, selectable one by one; SQLite
  files are listed and stay with the app plans. The plan of Easypanel now
  counts in the coverage: Easypanel's settings, the deployment files and the
  app definition of every Easypanel app are protected by it (Easypanel's own
  backups and logs are not required). (#71)
- Easypanel-only plan: code only of services whose code was uploaded (not
  from Git, an image or a template); the preview lists the source of every
  service. (#69)
- Pin snapshots: a pinned snapshot (restic tag `relyper-pinned`) is kept by
  every retention run and cannot be forgotten until it is unpinned; pin on
  the plan page, list on Infrastructure → Storage, MCP `pin_snapshot`. New
  app plans keep 12 monthly snapshots. (#67)
- Easypanel-only plan: Easypanel's own backups and action logs and the
  data folders of services are no longer in it; clearer labels. (#66)
- Easypanel-only plan: from the service folders only the files needed to
  deploy again; code from Git, `.git`, dependencies and build output are
  left out. (#65)
- Set up backups: "Easypanel configuration only (no app data)" creates one
  small plan with Easypanel's settings and the code of every service,
  without app volumes and databases; the preview shows the size of every
  path. Easypanel's shared settings are no longer copied into every app
  plan, and read-only binds holding other apps' data no longer count as
  data of the app that mounts them. (#64)
- Infrastructure tab "Storage": size of every repository on its storage
  and, per plan, kept snapshots, size of the latest backup and what the
  plan stores; "Measure now" runs restic stats. (#63)
- Infrastructure tab "Disaster recovery": the recovery report rendered in
  the UI, starting with "If the whole server is lost" (steps in order with
  this server's plans and apps), download and print / PDF. (#62)
- Dashboard "Needs attention" shows counts instead of every app; counts
  and tiles open the Infrastructure page with that status filter. (#61)
- Every app card lists its configuration as backup items: the app
  definition in the recovery report, for Easypanel services the service
  folder (`code/`) and Easypanel's settings (environment variables, domains,
  ports, Traefik, certificates). Easypanel itself is listed as its own app.
  SQLite databases inside volumes are found and shown. An app without a
  plan is never "fully protected"; the Docker guard no longer shows up as a
  stopped service. Disaster recovery for a lost Easypanel server. (#60)
- App cards show which databases an app has and which database in another
  app it connects to (from `DATABASE_URL`, `*_HOST` and SQLite variables;
  the Docker guard passes on only engine, host and database name). Old
  Swarm task containers from earlier deployments are no longer listed as
  services or backup targets (collapsed history instead); each volume is
  listed once per service. (#59)
- Every Easypanel service is its own app; the Easypanel project is shown as
  a label. Tags (Relyper Backup only, stored next to `config.json`) group
  apps across Easypanel projects: filter and search by tag, one backup plan
  per tag group with the dumps of all its databases, MCP tool
  `set_app_tags`. Plans for a whole Easypanel project keep working. (#56)
- Database servers with several databases are also dumped per database;
  `restore-databases.sh --database=<service>/<name>` restores one database
  of a shared server without touching the others. (#53)
- App plans back up the whole compose directory (with `.env`) and, for
  Easypanel apps, Easypanel's settings (domains, Traefik, certificates);
  the plan preview lets you choose every volume and bind mount; app
  definitions as JSON in the recovery report. (#52)
- Infrastructure page: summary badges filter the app list; stopped Swarm
  services are no longer reported as running on another node. (#50, #51)
- Health check every 5 s while the container starts, so a zero-downtime
  handover with an idle old container takes seconds. (#45)
- Guided app restore on the Infrastructure page (stage, then a runbook in
  restore order), `RESTORE.md` and `restore-databases.sh` in every app
  snapshot, network dependencies and restore order in the recovery report,
  bootstrap script `relyper-recover`, MCP tool `get_app_recovery_guide`.
  (#43)
- User menu at the top right (operator app and customer portal): who is
  signed in, sign-in method, role, tenant, what the role allows, sign out.
  (#42)
- While Relyper Identity is enabled, the local name/password sign-in (web
  login and MCP consent page) is hidden behind "Emergency access with a
  local user". (#39)
- Single Docker image built from source: web UI, server, verified restic,
  OpenSSH client, rclone; tini as init so stop signals reach backups;
  `/healthz` endpoint and container HEALTHCHECK; `docker-compose.yml`. (#11)
- SFTP: host keys are scanned per key type and shown with their SHA-256
  fingerprint; a key is only trusted after confirmation. Step-by-step
  connection test (DNS, TCP, host key, authentication, SFTP, directory, write
  test, restic repository, free space) with stable error categories. (#12)
- Branding: name, logo, favicon, About dialog with attribution to Backrest and
  restic; product name applied to the message catalogs at build time. (#14)
- Documentation: README, AGENTS, ARCHITECTURE, ROADMAP, SECURITY, DEPLOYMENT,
  DISASTER-RECOVERY, MCP (design only), UPSTREAM, NOTICE.
- Native MCP server at `/mcp` (Streamable HTTP): status, repository, SFTP,
  plan and schedule tools; scoped personal access tokens and OAuth 2.1 for
  remote connectors; server-side approval for restore, deletion, prune,
  retention changes and host key trust; audit log; MCP page in the web UI.
  (#17)
- Sign-in with Relyper Identity (OIDC) for the web UI and the MCP consent
  page, with roles from the provider (`backup_admin` approves MCP requests
  and manages tokens); local users stay as emergency access. See
  `IDENTITY.md`. (#18)
- Docker discovery (Compose, Swarm, Easypanel, single containers) and
  database dumps for PostgreSQL, MySQL, MariaDB, MongoDB and Redis with
  `relyper-dbdump`, verified by restoring into a throwaway container. (#20)
- Backup coverage based on completed snapshots, app backup plans with a dump
  hook, automatic database and file restore tests, recovery readiness,
  Markdown recovery report, notifications (`RELYPER_NOTIFY_URLS`) and the
  matching MCP tools. (#21)
- Web UI page "Infrastructure"; `docker-compose.apps.yml` with a filtering
  Docker socket proxy. (#22)

### Security

- Relyper Docker guard (`Dockerfile.docker-guard`): the only container with
  the Docker socket. It allows reading the Docker host, the fixed database
  dump scripts and isolated restore-test containers and refuses everything
  else; replaces the generic socket proxy, which allowed any command in any
  container and privileged containers. Container hardening in the compose
  files (read-only, dropped capabilities, no-new-privileges),
  `RELYPER_HOOK_COMMANDS=dbdump`, restic 0.20.0, Alpine 3.24, Go and npm
  dependency updates, docker CLI removed from the image. (#38)

### Changed

- The i18n plugin is vendored and checksummed instead of loaded from a CDN at
  build time. (#3)
- Upstream's release-please workflow removed; it requires Conventional
  Commits and failed on every push. (#16)

### Security

- SFTP setup no longer trusts host keys implicitly (upstream ran
  `ssh-keyscan` and wrote whatever it got into `known_hosts`). (#12)

### Fixed

- FTP repositories with a connection limit no longer hang during uploads:
  restic now sends at most one request less than the limit. rclone's FTP
  backend deadlocks when more requests wait for a session than it may
  open, and restic's default of 5 against the limit of 3 stopped every
  larger backup. The whole-pack download uses `--check-first` for the
  same reason. (#128)

- The dashboard shows a backup whose retention cleanup or hook failed as
  "backed up, with warnings" instead of plain green. On start, cleanups
  that failed on a stale restic lock are run again, and the failed attempts
  are removed once that worked. (#85)
- A stale restic lock no longer makes every later forget, prune and check
  fail (backups showed "!" although the snapshot was saved). Cancelled
  restic commands are interrupted instead of killed so they remove their
  lock, and stale locks are always removed before backup, forget, prune and
  check; the auto-unlock toggle is gone. (#84)
- The SFTP test no longer reports a host key mismatch when the server offers
  several key types and a different one was trusted. (#13)
