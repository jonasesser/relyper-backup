// relyper: client for the Infrastructure JSON API (/relyper/infra/), which
// sits behind the web UI authentication like the Connect services.
import { backendUrl } from "../../state/buildcfg";

const tokenKey = "backrest-ui-authToken";

// relyper #114: result of a key check (never contains the password).
export type KeyCheck = {
  repo: string;
  at: string;
  by?: string;
  ok: boolean;
  same_as_server?: boolean;
  key_id?: string;
  key_user?: string;
  key_host?: string;
  key_created?: string;
  keys?: number;
  message: string;
};

export type DataItem = {
  service: string;
  kind:
    | "data"
    | "database"
    | "database_files"
    | "service"
    | "deployment"
    | "compose_directory"
    | "service_folder"
    | "easypanel_settings"
    | "app_definition";
  name: string;
  path?: string;
  state: string;
  plan?: string;
  last_snapshot?: string;
  snapshot_id?: string;
  detail?: string;
  class?: string;
  // SQLite database files inside the data (relative paths).
  sqlite?: string[];
  // Size of a database (SQLite: file and write-ahead log).
  bytes?: number;
};

export type AppCoverage = {
  app: string;
  name: string;
  kind: string;
  state: string;
  protection: string;
  actions?: string[];
  databases?: string[];
  items: DataItem[];
  plans?: string[];
  notes?: string[];
  // Easypanel project of an Easypanel service.
  project?: string;
  // Relyper Backup tags; every tag forms a group app (kind "group").
  tags?: string[];
  // Members of a group app.
  members?: string[];
  // Databases the app connects to that run elsewhere.
  database_links?: DatabaseLink[];
  // Containers of earlier Swarm tasks (old deployments): history only.
  old_tasks?: OldTask[];
  // Marked "no backup wanted": the whole app, or these databases
  // ("<service>|<item name>").
  skipped?: boolean;
  skipped_databases?: string[];
  // Volumes and bind mounts marked so ("<service>|<item name>").
  skipped_items?: string[];
  // Where the app comes from: Git checkout or images (#106).
  source?: AppSource;
};

// relyper #106: where an app comes from.
export type GitSource = {
  service?: string;
  path: string;
  url?: string;
  branch?: string;
  commit?: string;
  subject?: string;
  author?: string;
  commit_time?: string;
  updated_at?: string;
};

export type ImageSource = {
  service: string;
  image: string;
  name: string;
  tag?: string;
  digest?: string;
  id?: string;
  created?: string;
  // Built on this host by Easypanel; in no registry.
  built?: boolean;
};

export type AppSource = {
  origin: "git" | "built" | "image";
  git?: GitSource[];
  images?: ImageSource[];
};

export type DatabaseLink = {
  from: string;
  engine: string;
  host?: string;
  database?: string;
  var: string;
  app?: string;
  service?: string;
};

export type OldTask = {
  service: string;
  container: string;
  image: string;
  state: string;
  status?: string;
};

export type DockerHost = {
  available: boolean;
  endpoint: string;
  version?: string;
  name?: string;
  swarm: boolean;
  easypanel: boolean;
  error?: string;
  // "guard": Relyper Docker guard; "unrestricted": raw socket or a generic proxy.
  access?: "guard" | "unrestricted";
  guard_features?: string[];
  // The Docker guard was built from another version and refuses some
  // scripts (redeploy the docker-guard service).
  guard_outdated?: boolean;
  // Plain-language reason when Docker is not reachable.
  hint?: string;
};

export type ServiceInfo = {
  name: string;
  container?: string;
  image: string;
  state: string;
  swarm_service?: string;
  networks?: string[];
  ports?: string[];
  restart_policy?: string;
  memory_limit_bytes?: number;
  cpu_limit?: number;
  depends_on?: string[];
  domains?: string[];
  database?: { engine: string };
  unsupported_database?: string;
};

export type Inventory = {
  apps: { id: string; services: ServiceInfo[] | null }[] | null;
};

export type CoverageReport = {
  generated_at: string;
  docker: DockerHost;
  max_age_hours: number;
  apps: AppCoverage[] | null;
  totals: Record<string, number>;
  plans_without_app?: string[];
};

export type Check = { name: string; status: string; detail: string };

export type StorageInfo = {
  free_bytes: number;
  total_bytes: number;
  checked_at: string;
  source: string;
  low: boolean;
};

export type OpSummary = {
  id: number;
  kind: string;
  plan?: string;
  repo: string;
  time: string;
  message?: string;
  hint?: string; // plain words: what the failure means
  next?: string; // when it runs again
};

export type Overview = {
  generated_at: string;
  level: string;
  docker_available: boolean;
  apps: Record<string, number>;
  apps_total: number;
  failed_24h: OpSummary[];
  failed_count_24h: number;
  resolved_count_24h?: number;
  running: OpSummary[];
  last_successful_backup?: OpSummary;
  last_successful_check?: OpSummary;
  last_verified_database_restore?: { subject: string; time: string };
  last_verified_file_restore?: { subject: string; time: string };
  repos: {
    repo: string;
    location: string;
    type: string;
    offsite: boolean;
    storage?: StorageInfo;
  }[];
  attention?: string[];
  backups_24h: Record<string, number>;
};

export type ReadinessReport = {
  generated_at: string;
  level: string;
  apps: { app: string; name: string; level: string; checks: Check[] }[] | null;
  repos:
    | {
        repo: string;
        location: string;
        type: string;
        offsite: boolean;
        last_check?: string;
        check_ok: boolean;
        storage?: StorageInfo;
      }[]
    | null;
};

export type AppPlan = {
  app: string;
  plan_id: string;
  repo_id?: string;
  paths: string[];
  dump_dir?: string;
  hook_command?: string;
  databases?: string[];
  skipped?: string[];
  warnings?: string[];
  notes?: string[];
  items?: PlanItem[];
  sources?: {
    service: string;
    source: "git" | "upload" | "image" | "unknown";
    image?: string;
    code: boolean;
    reason: string;
  }[];
  excludes?: string[];
};

export type PlanItem = {
  path: string;
  kind: "config" | "data" | "easypanel" | "dumps" | "inventory";
  service?: string;
  label: string;
  class?: string;
  selected: boolean;
  required?: boolean;
  note?: string;
  // relyper #104: files below the path, counted when the plan is proposed.
  size?: { bytes: number; files: number; complete: boolean };
};

export type VerifyResult = {
  service: string;
  database?: string;
  engine: string;
  image?: string;
  ok: boolean;
  problems?: string[];
  expected: Record<string, number> | null;
  restored: Record<string, number> | null;
  duration?: string;
};

// TestStep is one step of a restore test (relyper #93).
export type TestStep = {
  time: string;
  text: string;
  detail?: string;
  state: "running" | "ok" | "failed";
};

// TestRun is the latest restore test since the server started, also while
// it is running and when it failed before a result could be stored.
export type TestRun = {
  kind: "database" | "files";
  target: string;
  trigger: string;
  started: string;
  finished?: string;
  running: boolean;
  ok: boolean;
  error?: string;
  steps: TestStep[] | null;
};

export type VerifyRecord = {
  app: string;
  plan: string;
  repo?: string;
  snapshot_id: string;
  snapshot_time: string;
  time: string;
  ok: boolean;
  error?: string;
  results?: VerifyResult[];
  trigger: string;
  steps?: TestStep[];
  warnings?: string[];
  snapshots?: {
    plan: string;
    repo: string;
    snapshot_id: string;
    snapshot_time: string;
  }[];
};

export type RestoredFile = {
  path: string;
  size: number;
  ok: boolean;
  error?: string;
};

export type RestoreTestRecord = {
  plan: string;
  repo?: string;
  snapshot_id: string;
  snapshot_time?: string;
  time: string;
  ok: boolean;
  error?: string;
  files?: RestoredFile[];
  trigger: string;
  steps?: TestStep[];
  warnings?: string[];
};

// NextTest: when the next automatic restore test runs. at is the earliest
// time (in the past: within the next hour); with after_backup the test
// waits for a new snapshot and at is when it runs anyway (relyper #99).
export type NextTest = {
  at: string;
  after_backup?: boolean;
};

export type TestSummary = {
  time: string;
  ok: boolean;
  error?: string;
  warnings?: string[];
  summary: string;
  snapshot_time?: string;
  trigger: string;
};

export type TestOverviewRow = {
  kind: "database" | "files";
  target: string;
  name: string;
  apps: { id: string; name: string }[];
  running: boolean;
  last?: TestSummary;
  history: TestSummary[];
  next?: NextTest;
};

export type TestOverview = {
  interval_days: number;
  retest_hours: number;
  tests: TestOverviewRow[];
};

export type Results = {
  database_restore_tests: VerifyRecord[] | null;
  file_restore_tests: RestoreTestRecord[] | null;
  live_database_test?: TestRun | null;
  live_file_test?: TestRun | null;
  next_database_test?: NextTest | null;
  next_file_test?: NextTest | null;
};

// Where the operator's notifications go (no secrets).
export type NotificationStatus = {
  emails: string[];
  mail_server?: string;
  from?: string;
  mail_error?: string;
  other_targets: number;
  success_too: boolean;
};

export type NotificationResult = {
  target: string;
  ok: boolean;
  error?: string;
};

const url = (path: string) =>
  new URL(
    "relyper/infra/" + path,
    new URL(backendUrl, window.location.href),
  ).toString();

const headers = (): Record<string, string> => {
  const h: Record<string, string> = { "Content-Type": "application/json" };
  const token = localStorage.getItem(tokenKey);
  if (token) h["Authorization"] = "Bearer " + token;
  return h;
};

async function call<T>(path: string, body?: unknown): Promise<T> {
  const resp = await window.fetch(url(path), {
    method: body === undefined ? "GET" : "POST",
    headers: headers(),
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await resp.text();
  let data: any = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = null;
  }
  if (!resp.ok) {
    throw new Error(data?.error || `${resp.status} ${resp.statusText}`);
  }
  return data as T;
}

export type SetupOptions = {
  files_cron: string;
  database_cron: string;
  daily: number;
  weekly: number;
  monthly: number;
  yearly: number;
  excludes?: string[];
  limit_upload_kib?: number;
  compression?: string;
};

export type SetupProposal = {
  app: string;
  name: string;
  kind: string;
  plan?: AppPlan;
  error?: string;
  existing_plan: boolean;
  has_databases: boolean;
  size?: { bytes: number; files: number; complete: boolean };
  items?: {
    path: string;
    label: string;
    bytes: number;
    files: number;
    complete: boolean;
  }[];
};

export type SetupProposals = {
  apps: SetupProposal[];
  total_bytes: number;
  complete: boolean;
  storage?: Record<string, StorageInfo>;
  defaults: SetupOptions;
  mode?: "databases";
  notes?: string[];
  servers?: DatabaseServer[];
};

// A database on a server (setup scope "databases").
export type DatabaseEntry = {
  name: string;
  objects: number;
  // Size in the server (tables, indexes); -1 unknown.
  bytes: number;
  // false: the name cannot be dumped on its own.
  single: boolean;
  // Name to show when the name is a path (SQLite).
  label?: string;
  // Database users with access to it (owner and grants).
  users?: string[];
  used_by?: string[];
  plans?: string[];
};

export type DatabaseServer = {
  app: string;
  app_name: string;
  service: string;
  engine: string;
  state: string;
  bytes: number;
  per_database: boolean;
  databases?: DatabaseEntry[];
  used_by?: string[];
  plans?: string[];
  // Plans with all databases (also new ones) except some.
  all_plans?: { plan: string; except: string[] }[];
  error?: string;
};

// One database (or a whole server, database "*") for the database plan
// named plan.
export type DatabaseChoice = {
  plan: string;
  app: string;
  service: string;
  database: string;
};

export type SetupResult = { app: string; plan_id?: string; error?: string };

export type StageResult = {
  app: string;
  plan: string;
  snapshot_id: string;
  snapshot_time: string;
  target: string;
  operation_ids: number[];
  paths: string[];
};

export type GuideStep = { title: string; detail?: string; commands?: string[] };

// GuideDatabase is one database in the app's dumps (key service/name), or
// a whole server (key service/*, single false).
export type GuideDatabase = {
  key: string;
  plan: string;
  service: string;
  name?: string;
  engine: string;
  users?: string[];
  single: boolean;
};

export type RecoveryGuide = {
  app: string;
  plan?: string;
  staging: string;
  order: string[];
  steps: GuideStep[];
  notes?: string[];
  databases?: GuideDatabase[];
  source?: AppSource;
};

export type PlanUsage = {
  plan: string;
  apps?: string[];
  snapshots: number;
  latest_size_bytes: number;
  latest_added_bytes: number;
  latest_at?: string;
  added_bytes: number;
  without_summary?: number;
};

export type RepoUsage = {
  repo: string;
  location: string;
  stored_bytes: number;
  uncompressed_bytes?: number;
  snapshots: number;
  stats_at?: string;
  storage?: StorageInfo;
  plans: PlanUsage[];
  pinned?: PinnedSnapshot[];
  // used_bytes is what the limit is compared with: the latest stats plus
  // what backups added since then (estimated when used_estimated).
  used_bytes: number;
  used_estimated?: boolean;
  limit?: RepoLimit;
  limit_state?: "ok" | "warning" | "reached";
};

export type RepoLimit = {
  bytes: number;
  block: boolean;
  by?: string;
  at?: string;
};

// Share of the limit from which a repository is shown as almost full
// (LimitWarnPercent on the server).
export const LIMIT_WARN_PERCENT = 80;

export type PinnedSnapshot = {
  id: string;
  plan?: string;
  time: string;
  size_bytes?: number;
};

// PINNED_TAG marks a snapshot kept until it is unpinned (restic tag).
export const PINNED_TAG = "relyper-pinned";

export type PlanPath = {
  path: string;
  kind:
    | "data"
    | "easypanel_service"
    | "dumps"
    | "inventory"
    | "deployment"
    | "other";
  app?: string;
  service?: string;
  name?: string;
  container_path?: string;
  class?: string;
  excluded?: boolean;
};

export type PlanDatabase = {
  app?: string;
  service?: string;
  database: string;
  except?: string[];
};

export type PlanContents = {
  plan: string;
  paths: PlanPath[];
  databases?: PlanDatabase[];
  listed_files?: string;
  excludes?: string[];
};

// relyper #101: restic locks of a repository.
export type RepoLock = {
  created: string;
  age_minutes: number;
  exclusive: boolean;
  host: string;
  user?: string;
  pid: number;
  owner: "this_container" | "earlier_container" | "other_computer";
  stale: boolean;
};

export type RepoLocks = {
  repo: string;
  locks: RepoLock[];
  token?: string;
  can_remove: boolean;
  reason?: string;
  warning?: string;
};

export const infraApi = {
  planContents: (plan: string) =>
    call<PlanContents>(`plan-contents?plan=${encodeURIComponent(plan)}`),
  usage: () => call<RepoUsage[]>("usage"),
  coverage: (refresh = false) =>
    call<CoverageReport>("coverage" + (refresh ? "?refresh=1" : "")),
  readiness: () => call<ReadinessReport>("readiness"),
  inventory: () => call<Inventory>("inventory"),
  overview: () => call<Overview>("overview"),
  results: (app: string, plan: string) =>
    call<Results>(
      `results?app=${encodeURIComponent(app)}&plan=${encodeURIComponent(plan)}`,
    ),
  restoreTests: () => call<TestOverview>("restore-tests"),
  propose: (app: string) => call<AppPlan>("plan/propose", { app }),
  createPlan: (app: string, repo: string, planId: string, paths?: string[]) =>
    call<AppPlan>("plan/create", { app, repo, plan_id: planId, paths }),
  setPinned: (repo: string, snapshot: string, pinned: boolean) =>
    call<{ repo: string; snapshot: string; pinned: boolean }>("snapshots/pin", {
      repo,
      snapshot,
      pinned,
    }),
  setLimit: (repo: string, limitBytes: number, block: boolean) =>
    call<{ repo: string; limit: RepoLimit | null }>("limit/set", {
      repo,
      limit_bytes: limitBytes,
      block,
    }),
  repoLocks: (repo: string) =>
    call<RepoLocks>("locks?repo=" + encodeURIComponent(repo)),
  removeRepoLocks: (repo: string, token: string) =>
    call<{ repo: string; removed: RepoLock[]; message: string }>(
      "locks/remove",
      { repo, token },
    ),
  notifications: () => call<NotificationStatus>("notifications"),
  testNotifications: () =>
    call<{ results: NotificationResult[] }>("notify-test", {}),
  // relyper #114: check that a password opens the repository.
  repoKeyCheck: (repo: string) =>
    call<{ repo: string; last_check: KeyCheck | null }>(
      "repo-key?repo=" + encodeURIComponent(repo),
    ),
  checkRepoKey: (repo: string, password: string) =>
    call<KeyCheck>("repo-key/check", { repo, password }),
  setTags: (app: string, tags: string[]) =>
    call<{ app: string; tags: string[] }>("tags/set", { app, tags }),
  setSkip: (app: string, service: string, database: string, skip: boolean) =>
    call<{ app: string; service: string; database: string; skip: boolean }>(
      "skip/set",
      { app, service, database, skip },
    ),
  stageRestore: (app: string) => call<StageResult>("restore/stage", { app }),
  recoveryGuide: (app: string, staging?: string, databases?: string[]) =>
    call<RecoveryGuide>(
      `restore/guide?app=${encodeURIComponent(app)}` +
        (staging ? `&staging=${encodeURIComponent(staging)}` : "") +
        (databases || [])
          .map((d) => `&database=${encodeURIComponent(d)}`)
          .join(""),
    ),
  proposeSetup: (scope: string, apps?: string[]) =>
    call<SetupProposals>("setup/propose", { scope, apps }),
  createSetup: (
    apps: string[],
    repo: string,
    options: SetupOptions,
    mode?: string,
    groups?: Record<string, string[]>,
    databases?: DatabaseChoice[],
  ) =>
    call<SetupResult[]>("setup/create", {
      apps,
      repo,
      options,
      mode,
      groups,
      databases,
    }),
  dump: (app: string) => call<{ dumps: unknown[] }>("dump", { app }),
  verify: (app: string) => call<{ message: string }>("verify", { app }),
  restoreTest: (plan: string) =>
    call<{ message: string }>("restore-test", { plan }),
  report: async (): Promise<string> => {
    const resp = await window.fetch(url("report"), { headers: headers() });
    if (!resp.ok) throw new Error(`${resp.status} ${resp.statusText}`);
    return resp.text();
  },
};
