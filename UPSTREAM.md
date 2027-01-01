# Upstream

Relyper Backup is a downstream fork of [Backrest](https://github.com/garethgeorge/backrest).
The fork keeps Backrest's complete Git history so upstream releases can be
merged instead of re-applied by hand.

## Baseline

| | |
|---|---|
| Project | Backrest – https://github.com/garethgeorge/backrest |
| Version | **v1.14.1** (latest stable release at import time) |
| Commit | `875c9cb51e626a75276a64da42c6a9ec0695010a` |
| Imported | 2026-11-27 |
| License | GPL-3.0 (`LICENSE`, unchanged) |
| restic | 0.20.0 (pinned by `internal/resticinstaller`; upstream v1.14.1 pins 0.19.1) |

## Remotes

```bash
git remote add upstream https://github.com/garethgeorge/backrest.git
git fetch upstream --tags
```

`origin` is `jonasesser/relyper-backup`. Work happens on `main` (see
`AGENTS.md`).

## Where Relyper code lives

Rule: **add, don't edit.** New functionality goes into Relyper-owned paths.
Upstream files are only touched where a hook point is unavoidable, and every
such line carries a `relyper:` comment so it is easy to find during merges
(`git grep -n "relyper:"`).

| Relyper-owned path | Content |
|---|---|
| `internal/relyper/...` | Go packages (health endpoint, SFTP diagnostics, future MCP, discovery) |
| `cmd/relyper-healthcheck/` | container health probe |
| `proto/relyper/v1/` | Relyper API definitions (`relyper.v1.*` services) |
| `gen/go/relyper/`, `webui/gen/ts/relyper/` | generated code for the above |
| `webui/src/relyper/` | React components and API clients |
| `webui/relyper/` | build-time scripts (branding of message catalogs) |
| `webui/vendor/inlang/` | vendored i18n plugin |
| `webui/assets/relyper-*` | logo, icon, favicon |
| `Dockerfile`, `docker-compose.yml`, `.dockerignore` | source build of the single image |
| `Dockerfile.docker-guard`, `cmd/relyper-docker-guard/` | Relyper Docker guard (only holder of the Docker socket) |
| `.github/workflows/relyper-images.yml` | builds `Dockerfile.docker-guard` on every push (the guard image holds only `internal/relyper`, see `cmd/relyper-docker-guard/deps_test.go`) |
| `*.md` at the root (except `LICENSE`) | Relyper documentation |

### Upstream files changed (hook points)

Keep this list current; it is the merge checklist.

| File | Change | Issue |
|---|---|---|
| `cmd/backrest/backrest.go` | registers `/healthz` and the `relyper.v1.RelyperSftp` and `relyper.v1.RelyperFtp` services; calls `mcpapi.Setup` and mounts its routes (`/mcp`, OAuth, `relyper.v1.RelyperMcp`) via an extra variadic parameter of `newRootMux`; wraps the Backrest service and the authenticated routes with the read-only role gate (`internal/relyper/roles`); waits for the oplog lock and hands the data directory over between old and new instance (`internal/relyper/startup`) | #11, #12, #17, #32, #35, #37, #55 |
| `internal/api/backresthandler.go` | `SetupSftp` no longer adds host keys with `ssh-keyscan` (trust on first use) | #12 |
| `webui/src/api/client.ts` | `transport` exported for the Relyper clients; every response is passed to `relyper/app/session.ts` so a 401 opens the sign-in dialog | #12, #129 |
| `webui/src/test/setup.tsx` | global mock for `@/relyper/api` | #12 |
| `webui/src/features/repositories/AddRepoModal.tsx` | renders `SftpDiagnostics`; texts no longer promise automatic host key scanning; product name; storage type choice with the guided FTP / FTPS form (`FtpRepoSection` wraps the URI field, FTP env entries hidden from the generic env list, `validateFtpConfig`) | #12, #14, #55 |
| `webui/src/features/settings/SettingsModal.tsx` | product name in one hint; Relyper Identity (OIDC) status card in the Authentication section | #14, #30 |
| `webui/src/app/App.tsx` | Relyper logo, version opens the About dialog; sidebar entries and routes `/mcp` (MCP page), `/infra` (Infrastructure page) and `/customers` (Customers page); backup health summary above the dashboard; user menu at the top right (user, sign-in method, role, sign-out) instead of the logout button | #14, #17, #22, #28, #32, #33, #42 |
| `webui/index.html` | title and favicon; viewport meta tag for phones | #14, #70 |
| `webui/src/app/provider.tsx` | config is also reloaded when the page becomes visible again or a new `#/` route is opened from outside; a page restored from the back/forward cache is reloaded | #82 |
| `webui/src/api/streams/sharedStream.ts` | a lock request that ends at once waits a second before the next try; after three lock errors the tab streams on its own (the tight retry loop froze the tab) | #131 |
| `webui/src/app/main.tsx` | renders the customer portal instead of the operator app for `#/portal`; error boundary, `SessionWatch` and reload on a missing chunk of an old build | #33, #129 |
| `internal/auth/auth.go`, `internal/auth/middleware.go` | `SetExternalVerifier`: bearer tokens of Relyper Identity sessions are checked before the upstream JWT | #18 |
| `webui/src/features/auth/LoginModal.tsx` | renders `RelyperLogin` (sign-in with Relyper Identity) above the password fields; hides the password fields behind an emergency-access link while Relyper Identity is enabled | #18, #39 |
| `webui/package.json` | `start`, `build`, `build-windows`, `compile-i18n` run `relyper/brand-messages.mjs` first; `pnpm.overrides` for `sha.js` and `rollup` (security fixes of build tools) | #14, #38 |
| `internal/resticinstaller/resticinstaller.go` | `RequiredResticVersion` 0.20.0 | #38 |
| `internal/resticinstaller/verify.go` | `github.com/ProtonMail/go-crypto/openpgp` instead of the deprecated `golang.org/x/crypto/openpgp` (one argument added) | #38 |
| `internal/api/summarydashboard.go` | a backup whose forget or hook failed counts as warning (`internal/api/relyper_summary.go`) | #85 |
| `cmd/backrest/backrest.go` (lock repair) | starts `lockrepair.RunAfter` (with the data dir): removes locks of earlier containers of this instance, retries forgets that failed on a lock every 30 minutes, removes the failed attempts on success | #85, #100, #101 |
| `pkg/restic/restic.go` (`commandWithContext`) | a cancelled restic command gets SIGINT instead of SIGKILL so it removes its lock (`pkg/restic/relyper_cancel.go`) | #84 |
| `internal/orchestrator/repo/repo.go` | `UnlockIfAutoEnabled` always runs `restic unlock` (stale locks only), regardless of `auto_unlock` | #84 |
| `internal/orchestrator/repo/repo.go` | `Forget` and `Prune` pass `--retry-lock 15m` (`relyperWaitForLock` in the Relyper-owned `relyper_lock.go`), so they wait for a lock instead of failing | #100 |
| `internal/orchestrator/repo/repo.go` | `NewRepoOrchestrator` adds `-o rclone.connections=<limit-1>` for FTP repositories with a connection limit (`relyperConnectionOptions` in the Relyper-owned `relyper_ftpconns.go`), so rclone's FTP backend cannot deadlock | #128 |
| `internal/orchestrator/repo/repo.go` | `Restore` of FTP repositories goes through `restoreWholePacks` (Relyper-owned `relyper_restorewhole.go`): needed packs are downloaded as whole files into a local copy | #117 |
| `webui/src/features/repositories/AddRepoModal.tsx` (auto unlock) | auto-unlock toggle hidden (no effect any more) | #84 |
| `pkg/restic/restic.go` | `toForgetFlags` adds `--keep-tag relyper-pinned` next to other keep rules; `ForgetSnapshot` refuses pinned snapshots (helpers in the Relyper-owned `pkg/restic/relyper_pin.go`; `internal/orchestrator/repo/relyper_pin.go` adds `SetPinned`) | #67 |
| `webui/src/features/operations/OperationTreeView.tsx` | snapshot view: Pin/Unpin button, no Forget button for pinned snapshots; title and actions wrap instead of overlapping | #67, #70 |
| `webui/src/components/layout/MainContentArea.tsx`, `webui/src/components/common/SectionCard.tsx` | smaller paddings on phones | #70 |
| `webui/src/components/common/TwoPaneModal.tsx` | phones: full-screen dialog, section nav as a scrolling row above the form, save bar wraps | #70 |
| `webui/src/components/common/RetentionPolicyView.tsx` | time-bucketed retention fields in one column on phones | #70 |
| `webui/src/components/ui/toaster.tsx` | toasts use the screen width on phones | #70 |
| `webui/src/features/dashboard/SummaryDashboard.tsx` | long config/data paths wrap | #70 |
| `webui/src/features/plans/PlanView.tsx` | "Backup now" / dry run: "scheduled" right away; a lost connection (`isConnectionLost`, mobile Safari "Load failed") is not reported as a failed backup; "What this plan backs up" box (`webui/src/relyper/plans/PlanContents.tsx`) above the history | #81, #91 |
| `webui/src/features/repositories/RepoView.tsx` | "Repository key" box above the tabs: check that a password opens the repository (`webui/src/relyper/infra/RepoKeyCheck.tsx`; server side in the Relyper-owned `pkg/restic/relyper_keycheck.go`, `internal/orchestrator/repo/relyper_keycheck.go`, `internal/relyper/infra/keycheck.go`) | #114 |
| `internal/orchestrator/tasks/taskbackup.go` | `quota.Check` before the start hooks: a backup into a repository whose storage limit is reached (and set to stop backups) fails (`internal/relyper/quota`, limits in `internal/relyper/infra/limits.go`) | #90 |
| `internal/orchestrator/tasks/taskbackup.go` | `stallwatch.Start` around `repo.Backup`: when restic reports no progress for `RELYPER_BACKUP_STALL_MINUTES` the backup is cancelled and started again, 3 attempts in all (`internal/relyper/stallwatch`); bytes sent to the storage count as progress | #127, #128, #130 |
| `internal/orchestrator/tasks/taskbackup.go` | live transfer meter (`internal/relyper/livetransfer`) attached to the restic process; fills the Relyper fields of every status entry | #130 |
| `internal/orchestrator/tasks/taskprune.go` | `pruneretry.Next` in `Next`: a failed scheduled prune is repeated after 6 hours, 1 day and 3 days (`internal/relyper/pruneretry`) | #137 |
| `proto/v1/restic.proto` (+ generated code) | `BackupProgressStatusEntry` fields 1001–1006: elapsed/remaining seconds, read speed, bytes sent, upload speed, seconds without upload | #130 |
| `pkg/restic/outputs.go`, `pkg/restic/outputs_test.go` | `BackupProgressEntry` parses `seconds_elapsed` and `seconds_remaining` | #130 |
| `pkg/restic/restic.go` (`runCommandWithProgress`) | `relyperRun` instead of `cmd.Run()`: calls the start hook of the context with the restic pid (`pkg/restic/relyper_starthook.go`) | #130 |
| `webui/src/features/operations/OperationRow.tsx`, `webui/src/features/dashboard/SummaryDashboard.tsx`, `webui/src/components/layout/ActivityBar.tsx`, `webui/src/api/flowDisplayAggregator.ts` | live transfer figures of a running backup (`webui/src/relyper/progress/`) in the details, plan card, status bar (not on phones) and list subtitle | #130 |
| `internal/hook/types/command.go` | `hookpolicy.Check` before a command hook runs (`RELYPER_HOOK_COMMANDS`) | #38 |
| `webui/project.inlang/settings.json` | vendored message-format plugin; messages read from `.relyper-messages/` | #3, #14 |
| `webui/.gitignore`, `.dockerignore` | generated message catalogs; Docker build context | #11, #14 |
| `README.md`, `CHANGELOG.md` | replaced by Relyper versions; upstream versions are in Git history and upstream | #15 |
| `.github/workflows/release-please.yml` | deleted (needs Conventional Commits) | #16 |

Not changed on purpose: the Go module path `github.com/garethgeorge/backrest`,
the `BACKREST_*` environment variables, config file format, API package
`v1`, and the `messages/*.json` translation files. Changing any of these would
make every upstream merge conflict and break compatibility with existing
Backrest installations and documentation.

## Updating to a new upstream release

1. Read the upstream release notes and `CHANGELOG.md` of the new tag.
2. Fetch and merge the tag on a temporary branch:
   ```bash
   git fetch upstream --tags
   git switch -c upstream-merge main
   git merge --no-ff v1.X.Y
   ```
3. Resolve conflicts:
   - `README.md`, `CHANGELOG.md`: keep ours.
   - `.github/workflows/release-please.yml`: keep it deleted (#16).
   - Hook point files from the table above: take upstream's version, then
     re-apply the `relyper:` lines.
   - `webui/pnpm-lock.yaml`: take upstream's, then `pnpm install` (pnpm 9)
     and commit the result.
   - Generated code (`gen/`, `webui/gen/`): take upstream's, then regenerate
     everything with `cd proto && ./update.sh` using the plugin versions
     named in the generated file headers.
4. Run the full checks (see "Regression checks" below).
5. Build and smoke-test the Docker image (`DEPLOYMENT.md`).
6. Fast-forward `main`, update the baseline table above and `CHANGELOG.md`,
   push.

AI-assisted merges follow the same steps. They must not skip tests, code
review or the restore check.

## Regression checks

Run before and after every merge:

```bash
go build ./...
go test ./...                          # upstream + Relyper Go tests
(cd webui && pnpm install --frozen-lockfile && pnpm test && pnpm run check)
docker build -t relyper-backup:test .  # see DEPLOYMENT.md
```

The tests that protect Relyper behaviour:

- `internal/relyper/sshdiag`: SFTP host key trust (no blind trust, no
  replacement of recorded keys), connection diagnostics against an in-process
  SSH/SFTP server, password never in output.
- `internal/relyper/health`, `cmd/relyper-healthcheck`: health endpoint and
  probe.
- `webui/src/relyper/**`: SFTP UI, URI parsing, branding of message catalogs,
  upstream attribution in the About dialog.

Upstream's tests (`pkg/restic`, `internal/orchestrator`, `test/e2e`, web UI)
cover backup, retention (forget), prune, check and restore with disposable
local repositories.

Known environment-dependent failures (not regressions): when run as root,
three `pkg/restic` tests that expect an unreadable file fail because root can
read it; `webui.TestServeIndexGzip` fails unless `webui/dist/index.html.gz`
exists (upstream CI creates a fake one).

## Dependencies

- restic: bumped upstream in `internal/resticinstaller`; arrives with merges.
  Do not bump it independently without running the restic tests.
- Go and npm dependencies: follow upstream where possible. Security updates
  in between get their own issue and a full test run.
- The vendored inlang plugin is updated as described in
  `webui/vendor/inlang/README.md`.

## Upstream CI and release workflows

`.github/workflows/release-please.yml` is removed (#16): it builds releases
from Conventional Commit messages, which this repository does not use
(`#N Titel`), so it failed on every push. **When merging upstream, delete it
again if it comes back.** Relyper releases will come from an own CI.

The rest of `.github/` is still upstream's. The release workflows, the docs
deployment and the restic update workflow expect upstream's secrets and
infrastructure and fail or do nothing useful in this repository; Dependabot
opens upstream-style update PRs. Whether to disable them is an open decision
(see `ROADMAP.md`).

## Configuration and data migrations

Relyper Backup does not change the config format yet. Upstream migrations in
`internal/config/migrations` run automatically on start. When Relyper needs
its own configuration, it will live in a separate file next to `config.json`
so upstream migrations never see it.
