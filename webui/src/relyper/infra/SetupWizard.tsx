// relyper: backup setup wizard on the Infrastructure page. Step 1 selects
// the whole Docker environment, all Easypanel projects or single apps; step
// 2 shows one proposed plan per app with the measured data size and lets the
// user set schedule, retention, exclusions, upload limit and compression;
// step 3 creates the plans. Single directories or databases outside an app
// use the normal "Add plan" form.
import React, { useEffect, useState } from "react";
import {
  Badge,
  Box,
  Flex,
  Input,
  NativeSelect,
  Stack,
  Text,
  Textarea,
} from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import { Field } from "../../components/ui/field";
import { Checkbox } from "../../components/ui/checkbox";
import { AddRepoLink } from "./AddRepoLink";
import { formatBytes } from "./format";
import {
  DatabaseSetup,
  DbSelection,
  initialSelection,
  planName,
  toChoices,
} from "./DatabaseSetup";
import { useConfig } from "../../app/provider";
import {
  AppCoverage,
  SetupOptions,
  SetupProposals,
  SetupResult,
  infraApi,
} from "./infraApi";

export { formatBytes };

const errMsg = (e: any) => e?.message || String(e);

const Check = ({
  checked,
  onChange,
  children,
  testid,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  children: React.ReactNode;
  testid?: string;
}) => (
  <Checkbox
    checked={checked}
    onCheckedChange={(e) => onChange(!!e.checked)}
    size="sm"
    data-testid={testid}
  >
    {children}
  </Checkbox>
);

export const SetupWizard = ({
  apps,
  easypanel,
  onDone,
  guardOutdated = false,
}: {
  apps: AppCoverage[];
  easypanel: boolean;
  guardOutdated?: boolean;
  onDone: () => void;
}) => {
  const [config] = useConfig();
  const repos = (config?.repos || []).filter((r) => !r.originInstanceId);
  const [scope, setScope] = useState("all");
  const [picked, setPicked] = useState<Record<string, boolean>>({});
  const [proposals, setProposals] = useState<SetupProposals | null>(null);
  const [include, setInclude] = useState<Record<string, boolean>>({});
  // Databases mode: chosen databases and their plans.
  const [dbSel, setDbSel] = useState<DbSelection>({});
  const [dbPlans, setDbPlans] = useState<string[]>([]);
  const [opts, setOpts] = useState<SetupOptions | null>(null);
  const [excludes, setExcludes] = useState("");
  const [repo, setRepo] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [results, setResults] = useState<SetupResult[] | null>(null);

  useEffect(() => {
    if (!repo && repos.length > 0) setRepo(repos[0].id);
  }, [repos, repo]);

  const preview = async () => {
    setBusy(true);
    setError(null);
    setResults(null);
    try {
      const sel = Object.keys(picked).filter((k) => picked[k]);
      const p = await infraApi.proposeSetup(
        scope,
        scope === "apps" ? sel : undefined,
      );
      setProposals(p);
      setOpts(p.defaults);
      const inc: Record<string, boolean> = {};
      p.apps.forEach((a) => (inc[a.app] = !!a.plan && !a.existing_plan));
      setInclude(inc);
      if (p.mode === "databases") {
        const servers = p.servers || [];
        setDbSel(initialSelection(servers));
        setDbPlans([...new Set(servers.map((x) => planName(x.app_name)))]);
      }
    } catch (e) {
      setError(errMsg(e));
    } finally {
      setBusy(false);
    }
  };

  const create = async () => {
    if (!proposals || !opts) return;
    setBusy(true);
    setError(null);
    try {
      const dbMode = proposals.mode === "databases";
      const res = await infraApi.createSetup(
        dbMode
          ? []
          : proposals.apps.filter((a) => include[a.app]).map((a) => a.app),
        repo,
        {
          ...opts,
          excludes: excludes
            .split("\n")
            .map((s) => s.trim())
            .filter(Boolean),
        },
        proposals.mode,
        undefined,
        dbMode ? choices : undefined,
      );
      setResults(res);
      setProposals(null);
      onDone();
    } catch (e) {
      setError(errMsg(e));
    } finally {
      setBusy(false);
    }
  };

  const num = (k: keyof SetupOptions, label: string) => (
    <Field label={label} w="90px">
      <Input
        size="sm"
        type="number"
        min={0}
        value={String(opts?.[k] ?? 0)}
        onChange={(e) =>
          setOpts({ ...opts!, [k]: parseInt(e.target.value || "0", 10) })
        }
      />
    </Field>
  );

  const dbMode = proposals?.mode === "databases";
  const servers = proposals?.servers || [];
  const choices = dbMode ? toChoices(servers, dbSel) : [];
  const chosen = dbMode
    ? []
    : proposals?.apps.filter((a) => include[a.app]) || [];
  const planCount = dbMode
    ? new Set(choices.map((c) => c.plan)).size
    : chosen.length;
  const chosenBytes = dbMode
    ? choices.reduce((n, c) => {
        const s = servers.find(
          (x) => x.app === c.app && x.service === c.service,
        );
        const dbBytes = (name: string) =>
          Math.max(s?.databases?.find((d) => d.name === name)?.bytes ?? 0, 0);
        if (c.database === "*") return n + Math.max(s?.bytes ?? 0, 0);
        // An excluded database is not in the plan.
        if (c.database.startsWith("!")) return n - dbBytes(c.database.slice(1));
        return n + dbBytes(c.database);
      }, 0)
    : chosen.reduce((n, a) => n + (a.size?.bytes || 0), 0);
  const chosenComplete = dbMode
    ? servers.every((s) => s.bytes >= 0)
    : chosen.every((a) => a.size?.complete);
  const storage = proposals?.storage?.[repo];

  return (
    <Stack gap={4} fontSize="sm" data-testid="setup-wizard">
      <Text color="fg.muted">
        Creates one backup plan per app: its volumes, bind mounts and deployment
        files, plus consistent database dumps before every backup. For a single
        directory or database outside an app use “Add plan” in the sidebar.
      </Text>

      <Stack gap={2}>
        <Text fontWeight="medium">1. What should be backed up?</Text>
        <NativeSelect.Root size="sm" width={{ base: "100%", md: "380px" }}>
          <NativeSelect.Field
            value={scope}
            onChange={(e) => setScope(e.target.value)}
            data-testid="setup-scope"
          >
            <option value="all">Entire Docker environment</option>
            {easypanel && (
              <option value="easypanel_config">
                Easypanel configuration only (no app data)
              </option>
            )}
            {easypanel && (
              <option value="easypanel">Entire Easypanel environment</option>
            )}
            <option value="databases">
              Databases only (dumps of every database)
            </option>
            <option value="apps">Selected projects and apps</option>
          </NativeSelect.Field>
          <NativeSelect.Indicator />
        </NativeSelect.Root>
        {scope === "easypanel_config" && (
          <Text color="fg.muted" data-testid="setup-scope-help">
            One small plan for Easypanel itself: its settings (environment
            variables, domains, ports, Traefik routes, certificates) and what
            each service needs to deploy again (.env, compose files, Dockerfile;
            code only when it was uploaded, not from Git, an image or a
            template). No volumes, databases, dependencies or build output. Add
            the app plans later.
          </Text>
        )}
        {scope === "databases" && (
          <Text color="fg.muted" data-testid="setup-scope-help">
            Every database server with its databases. Choose databases and put
            them into plans; each plan dumps them right before its backup.
          </Text>
        )}
        {scope === "apps" && (
          <Flex gap={3} wrap="wrap">
            {apps.map((a) => (
              <Check
                key={a.app}
                checked={!!picked[a.app]}
                onChange={(v) => setPicked({ ...picked, [a.app]: v })}
              >
                {a.name}{" "}
                <Text as="span" color="fg.muted">
                  ({a.kind})
                </Text>
              </Check>
            ))}
          </Flex>
        )}
        <Box>
          <Button
            size="sm"
            onClick={preview}
            loading={busy && !proposals}
            disabled={scope === "apps" && !Object.values(picked).some((v) => v)}
            data-testid="setup-preview"
          >
            Propose plans
          </Button>
        </Box>
      </Stack>

      {error && <Text color="red.500">{error}</Text>}

      {proposals && opts && (
        <>
          <Stack gap={2} data-testid="setup-proposals">
            <Text fontWeight="medium">
              2. {dbMode ? "Databases" : "Proposed plans"}
            </Text>
            {dbMode && (
              <DatabaseSetup
                guardOutdated={guardOutdated}
                servers={servers}
                sel={dbSel}
                setSel={setDbSel}
                plans={dbPlans}
                setPlans={setDbPlans}
              />
            )}
            {!dbMode && proposals.apps.length === 0 && (
              <Text color="fg.muted">No apps found for this selection.</Text>
            )}
            {!dbMode &&
              (proposals.notes || []).map((n) => (
                <Text key={n} color="fg.muted">
                  {n}
                </Text>
              ))}
            {!dbMode &&
              proposals.apps.map((a) => (
                <Box
                  key={a.app}
                  borderWidth="1px"
                  borderRadius="md"
                  px={3}
                  py={2}
                  wordBreak="break-word"
                >
                  <Flex gap={2} align="center" wrap="wrap">
                    <Check
                      checked={!!include[a.app]}
                      onChange={(v) => setInclude({ ...include, [a.app]: v })}
                      testid={`setup-include-${a.name}`}
                    >
                      <b>{a.name}</b>
                    </Check>
                    {a.plan && <Badge>{a.plan.plan_id}</Badge>}
                    {a.has_databases && (
                      <Badge colorPalette="blue">databases</Badge>
                    )}
                    {a.existing_plan && (
                      <Badge colorPalette="orange">plan exists</Badge>
                    )}
                    {a.size ? (
                      <Text color="fg.muted">
                        {a.size.complete ? "" : "at least "}
                        {formatBytes(a.size.bytes)} in {a.size.files} files
                      </Text>
                    ) : null}
                  </Flex>
                  {a.error && <Text color="red.500">{a.error}</Text>}
                  {a.plan?.databases && a.plan.databases.length > 0 && (
                    <Text>Dumps: {a.plan.databases.join(", ")}</Text>
                  )}
                  {(a.plan?.skipped || []).map((s) => (
                    <Text key={s} color="orange.500">
                      Not included: {s}
                    </Text>
                  ))}
                  {(a.plan?.warnings || []).map((s) => (
                    <Text key={s} color="orange.500">
                      {s}
                    </Text>
                  ))}
                  {(a.plan?.notes || []).map((s) => (
                    <Text key={s} color="fg.muted">
                      {s}
                    </Text>
                  ))}
                  {a.plan?.sources && a.plan.sources.length > 0 && (
                    <details data-testid={`setup-sources-${a.name}`}>
                      <summary style={{ cursor: "pointer" }}>
                        Where the code comes from (
                        {a.plan.sources.filter((x) => x.code).length} of{" "}
                        {a.plan.sources.length} services uploaded, code backed
                        up)
                      </summary>
                      <Stack gap={0.5} mt={1}>
                        {[...a.plan.sources]
                          .sort(
                            (x, y) =>
                              Number(y.code) - Number(x.code) ||
                              x.service.localeCompare(y.service),
                          )
                          .map((x) => (
                            <Flex key={x.service} gap={2} wrap="wrap">
                              <Badge
                                colorPalette={x.code ? "green" : "gray"}
                                flexShrink={0}
                              >
                                {x.source}
                              </Badge>
                              <Text fontWeight="medium">{x.service}</Text>
                              <Text color="fg.muted" minW={0}>
                                {x.code ? "code backed up: " : "no code: "}
                                {x.reason}
                              </Text>
                            </Flex>
                          ))}
                      </Stack>
                    </details>
                  )}
                  {a.items && a.items.length > 0 && (
                    <details>
                      <summary style={{ cursor: "pointer" }}>
                        What is in it ({a.items.length})
                      </summary>
                      <Stack
                        gap={0.5}
                        mt={1}
                        data-testid={`setup-items-${a.name}`}
                      >
                        {a.items.map((it) => (
                          <Flex key={it.path} gap={2} justify="space-between">
                            <Text minW={0} title={it.path}>
                              {it.label}
                            </Text>
                            <Text color="fg.muted" flexShrink={0}>
                              {it.complete ? "" : "≥ "}
                              {formatBytes(it.bytes)}
                            </Text>
                          </Flex>
                        ))}
                      </Stack>
                    </details>
                  )}
                </Box>
              ))}
          </Stack>

          <Stack gap={3}>
            <Text fontWeight="medium">3. Options</Text>
            {repos.length === 0 ? (
              <AddRepoLink />
            ) : (
              <Field label="Repository" w={{ base: "100%", md: "260px" }}>
                <NativeSelect.Root size="sm">
                  <NativeSelect.Field
                    value={repo}
                    onChange={(e) => setRepo(e.target.value)}
                    data-testid="setup-repo"
                  >
                    {repos.map((r) => (
                      <option key={r.id} value={r.id}>
                        {r.id}
                      </option>
                    ))}
                  </NativeSelect.Field>
                  <NativeSelect.Indicator />
                </NativeSelect.Root>
              </Field>
            )}
            <Flex gap={3} wrap="wrap">
              <Field
                label={
                  dbMode
                    ? "Database plans (cron)"
                    : "Apps with databases (cron)"
                }
                w={{ base: "100%", md: "220px" }}
                helperText="Default: every 6 hours"
              >
                <Input
                  size="sm"
                  value={opts.database_cron}
                  onChange={(e) =>
                    setOpts({ ...opts, database_cron: e.target.value })
                  }
                />
              </Field>
              {!dbMode && (
                <Field
                  label="Other apps (cron)"
                  w={{ base: "100%", md: "220px" }}
                  helperText="Default: daily at night; each new plan gets its own start time between 01:00 and 05:40"
                >
                  <Input
                    size="sm"
                    value={opts.files_cron}
                    onChange={(e) =>
                      setOpts({ ...opts, files_cron: e.target.value })
                    }
                  />
                </Field>
              )}
            </Flex>
            <Flex gap={3} wrap="wrap">
              {num("daily", "Daily")}
              {num("weekly", "Weekly")}
              {num("monthly", "Monthly")}
              {num("yearly", "Yearly")}
            </Flex>
            <Flex gap={3} wrap="wrap" align="flex-start">
              <Field
                label="Exclude patterns"
                w={{ base: "100%", md: "260px" }}
                helperText="One glob per line, e.g. *.log"
              >
                <Textarea
                  size="sm"
                  rows={3}
                  value={excludes}
                  onChange={(e) => setExcludes(e.target.value)}
                />
              </Field>
              <Field
                label="Upload limit (KiB/s)"
                w="160px"
                helperText="0 = unlimited"
              >
                <Input
                  size="sm"
                  type="number"
                  min={0}
                  value={String(opts.limit_upload_kib || 0)}
                  onChange={(e) =>
                    setOpts({
                      ...opts,
                      limit_upload_kib: parseInt(e.target.value || "0", 10),
                    })
                  }
                />
              </Field>
              <Field label="Compression" w="140px">
                <NativeSelect.Root size="sm">
                  <NativeSelect.Field
                    value={opts.compression || "auto"}
                    onChange={(e) =>
                      setOpts({ ...opts, compression: e.target.value })
                    }
                  >
                    <option value="auto">auto</option>
                    <option value="max">max</option>
                    <option value="off">off</option>
                  </NativeSelect.Field>
                  <NativeSelect.Indicator />
                </NativeSelect.Root>
              </Field>
            </Flex>
            <Text color="fg.muted" data-testid="setup-estimate">
              {dbMode ? (
                <>
                  Chosen: {chosenComplete ? "" : "at least "}
                  {formatBytes(chosenBytes)} in the database servers (dumps are
                  usually smaller).{" "}
                </>
              ) : (
                <>
                  Data to back up: {chosenComplete ? "" : "at least "}
                  {formatBytes(chosenBytes)} (measured now, before deduplication
                  and compression; database dumps not included).{" "}
                </>
              )}
              {storage
                ? `Free in ${repo}: ${formatBytes(storage.free_bytes)} of ${formatBytes(storage.total_bytes)}.`
                : `Free storage of ${repo} has not been measured.`}{" "}
              Repository checks and restore tests follow the repository and
              verification settings.
            </Text>
            <Box>
              <Button
                size="sm"
                colorPalette="blue"
                onClick={create}
                loading={busy}
                disabled={!repo || planCount === 0}
                data-testid="setup-create"
              >
                Create {planCount} plan{planCount === 1 ? "" : "s"}
              </Button>
            </Box>
          </Stack>
        </>
      )}

      {results && (
        <Stack gap={1} data-testid="setup-results">
          <Text fontWeight="medium">Result</Text>
          {results.map((r) => (
            <Text key={r.app} color={r.error ? "red.500" : "green.600"}>
              {r.app}: {r.error ? r.error : `plan ${r.plan_id} created`}
            </Text>
          ))}
          <Text color="fg.muted">
            The first backups run on schedule; start one now from the plan page
            if you like.
          </Text>
        </Stack>
      )}
    </Stack>
  );
};

export default SetupWizard;
