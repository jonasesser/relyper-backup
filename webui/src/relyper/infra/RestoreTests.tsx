// relyper: restore tests of an app on the Infrastructure page (#93). Shows
// what a test does while it runs (step by step), the result per database
// and per sample file, and that live data is never touched.
import React, { useCallback, useEffect, useState } from "react";
import { Badge, Box, Flex, Spinner, Stack, Text } from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import { alerts } from "../../components/common/Alerts";
import {
  infraApi,
  NextTest,
  RestoreTestRecord,
  Results,
  TestRun,
  TestStep,
  VerifyRecord,
  VerifyResult,
} from "./infraApi";
import { formatBytes } from "./format";

const time = (s?: string) => (s ? new Date(s).toLocaleTimeString() : "");
const dateTime = (s?: string) => (s ? new Date(s).toLocaleString() : "");
const ms = (s?: string) => (s ? new Date(s).getTime() : 0);

const duration = (from?: string, to?: string) => {
  const d = Math.max(0, Math.round((ms(to) - ms(from)) / 1000));
  if (!from || !to) return "";
  if (d < 60) return `${d} s`;
  return `${Math.floor(d / 60)} min ${d % 60} s`;
};

const errMsg = (e: unknown) => (e instanceof Error ? e.message : String(e));

// What one test block shows: the latest run while it runs (or when it
// failed before a result was stored), otherwise the latest stored result.
type View<R> = {
  running: boolean;
  ok: boolean;
  started: string;
  finished?: string;
  error?: string;
  steps: TestStep[];
  trigger: string;
  record?: R; // the stored result, when the view shows one
};

export const pickView = <R extends { time: string; ok: boolean }>(
  live: TestRun | null | undefined,
  record:
    (R & { error?: string; steps?: TestStep[]; trigger: string }) | undefined,
): View<R> | null => {
  if (live && (live.running || !record || ms(live.started) > ms(record.time))) {
    return {
      running: live.running,
      ok: live.ok,
      started: live.started,
      finished: live.finished,
      error: live.error,
      steps: live.steps || [],
      trigger: live.trigger,
    };
  }
  if (!record) return null;
  const steps = record.steps || [];
  return {
    running: false,
    ok: record.ok,
    started: record.time,
    finished: steps.length ? steps[steps.length - 1].time : undefined,
    error: record.error,
    steps,
    trigger: record.trigger,
    record,
  };
};

const StepIcon = ({ state }: { state: TestStep["state"] }) => {
  if (state === "running")
    return <Spinner size="xs" color="blue.500" mt="3px" flexShrink={0} />;
  return (
    <Text
      as="span"
      w="12px"
      flexShrink={0}
      fontWeight="bold"
      color={state === "ok" ? "green.500" : "red.500"}
    >
      {state === "ok" ? "✓" : "✗"}
    </Text>
  );
};

export const StepList = ({ steps }: { steps: TestStep[] }) => (
  <Stack gap={1} fontSize="xs" data-testid="test-steps">
    {steps.map((s, i) => (
      <Flex key={i} gap={2} align="flex-start" data-state={s.state}>
        <StepIcon state={s.state} />
        <Box flex="1" minW={0}>
          <Text wordBreak="break-word">
            {s.text}
            {s.state === "running" && "…"}
          </Text>
          {s.detail && (
            <Text
              color={s.state === "failed" ? "red.500" : "fg.muted"}
              wordBreak="break-word"
            >
              {s.detail}
            </Text>
          )}
        </Box>
        <Text color="fg.muted" flexShrink={0}>
          {time(s.time)}
        </Text>
      </Flex>
    ))}
  </Stack>
);

// The counts recorded at dump time are per database: tables (SQL engines,
// SQLite), collections (MongoDB) or keys (Redis).
const unit = (engine: string, n: number) => {
  const [one, many] =
    engine === "mongodb"
      ? ["collection", "collections"]
      : engine === "redis"
        ? ["key", "keys"]
        : ["table", "tables"];
  return `${n.toLocaleString()} ${n === 1 ? one : many}`;
};

const DatabaseResult = ({ r }: { r: VerifyResult }) => {
  const names = Object.keys(r.expected || {}).sort();
  return (
    <Box borderTopWidth="1px" pt={2} data-testid="db-result">
      <Flex gap={2} align="center" wrap="wrap">
        <Badge colorPalette={r.ok ? "green" : "red"}>
          {r.ok ? "OK" : "Failed"}
        </Badge>
        <Text fontWeight="medium" wordBreak="break-word">
          {r.service}
          {r.database && r.database !== r.service ? ` / ${r.database}` : ""}
        </Text>
        <Text color="fg.muted">
          {r.engine}
          {r.duration ? ` · ${r.duration}` : ""}
        </Text>
      </Flex>
      {(r.problems || []).map((p) => (
        <Text key={p} color="red.500" wordBreak="break-word">
          {p}
        </Text>
      ))}
      {names.length > 0 && (
        <Box maxH="240px" overflowY="auto" mt={1}>
          <Text color="fg.muted">At backup time → after the restore:</Text>
          {names.map((n) => {
            const want = r.expected![n];
            const got = r.restored?.[n];
            return (
              <Flex
                key={n}
                gap={2}
                justify="space-between"
                color={got === want ? undefined : "red.500"}
                data-testid="db-count"
              >
                <Text wordBreak="break-all">{n}</Text>
                <Text flexShrink={0}>
                  {unit(r.engine, want)} →{" "}
                  {got === undefined ? "missing" : unit(r.engine, got)}
                </Text>
              </Flex>
            );
          })}
        </Box>
      )}
    </Box>
  );
};

const FileResults = ({ files }: { files: RestoreTestRecord["files"] }) => (
  <Stack gap={1} data-testid="file-results">
    {(files || []).map((f) => (
      <Flex key={f.path} gap={2} align="flex-start">
        <StepIcon state={f.ok ? "ok" : "failed"} />
        <Box flex="1" minW={0}>
          <Text wordBreak="break-all">{f.path}</Text>
          <Text color={f.ok ? "fg.muted" : "red.500"}>
            {formatBytes(f.size)}
            {f.ok ? " · restored, size matches" : ` · ${f.error}`}
          </Text>
        </Box>
      </Flex>
    ))}
  </Stack>
);

export const triggerLabel = (t: string) =>
  t === "schedule" ? "automatic" : t === "manual" ? "started manually" : t;

// nextLabel says when the next automatic test runs (relyper #99).
export const nextLabel = (n?: NextTest | null, now = Date.now()) => {
  if (!n) return "";
  if (ms(n.at) <= now) return "Next automatic test: within the next hour";
  if (n.after_backup)
    return `Next automatic test: after the next backup, at the latest ${dateTime(n.at)}`;
  return `Next automatic test: ${dateTime(n.at)}`;
};

// TestStatus is the badge of a test: running, OK, OK with a warning,
// failed or not run yet.
export const TestStatus = ({
  running,
  ok,
  warnings,
  ran,
}: {
  running: boolean;
  ok: boolean;
  warnings?: number;
  ran: boolean;
}) => {
  if (running)
    return (
      <Badge colorPalette="blue" data-testid="test-running">
        <Spinner size="xs" /> running
      </Badge>
    );
  if (!ran) return <Badge colorPalette="gray">not run yet</Badge>;
  if (!ok) return <Badge colorPalette="red">Failed</Badge>;
  if (warnings)
    return (
      <Badge colorPalette="orange" data-testid="test-warning">
        OK after retry
      </Badge>
    );
  return <Badge colorPalette="green">OK</Badge>;
};

export const statusAccent = (
  running: boolean,
  ran: boolean,
  ok: boolean,
  warnings?: number,
) =>
  running
    ? "blue.500"
    : !ran
      ? "border"
      : !ok
        ? "red.500"
        : warnings
          ? "orange.400"
          : "green.500";

export const Warnings = ({ list }: { list?: string[] }) =>
  list && list.length ? (
    <Stack gap={0.5} mt={1} data-testid="test-warnings">
      {list.map((w, i) => (
        <Text
          key={i}
          fontSize="xs"
          color="orange.600"
          _dark={{ color: "orange.300" }}
          wordBreak="break-word"
        >
          Warning: {w}
        </Text>
      ))}
    </Stack>
  ) : null;

const TestBlock = <R extends VerifyRecord | RestoreTestRecord>({
  title,
  view,
  previous,
  summary,
  details,
  busy,
  onRun,
  testId,
  next,
}: {
  next?: NextTest | null;
  title: string;
  view: View<R> | null;
  previous?: R;
  summary?: string;
  details?: React.ReactNode;
  busy: boolean;
  onRun: () => void;
  testId: string;
}) => {
  const [open, setOpen] = useState<boolean | null>(null);
  const running = !!view?.running;
  // Steps are open while a test runs and after a failure, unless the user
  // closed them.
  const shown = open ?? (running || (!!view && !view.ok));
  const current = view?.steps.filter((s) => s.state === "running").pop();
  const needsRun = !running && (!view || !view.ok);
  const warnings = view?.record?.warnings;
  const accent = statusAccent(running, !!view, !!view?.ok, warnings?.length);
  const hasDetails = !!view && view.steps.length + (details ? 1 : 0) > 0;
  // relyper: each test is its own card: name, state and its button on one
  // row, then what happened, then the step log on request.
  return (
    <Box
      data-testid={testId}
      fontSize="sm"
      borderWidth="1px"
      borderLeftWidth="4px"
      borderLeftColor={accent}
      borderRadius="md"
      p={3}
      bg="bg.panel"
    >
      <Flex gap={2} align="center" justify="space-between" wrap="wrap">
        <Flex gap={2} align="center" wrap="wrap" minW={0}>
          <Text fontWeight="semibold">{title}</Text>
          <TestStatus
            running={running}
            ok={!!view?.ok}
            ran={!!view}
            warnings={warnings?.length}
          />
        </Flex>
        {/* relyper: a failed or missing test gets a prominent button. */}
        <Button
          size="sm"
          variant={needsRun ? "solid" : "outline"}
          colorPalette={needsRun ? "blue" : undefined}
          loading={busy}
          disabled={running}
          onClick={onRun}
          data-testid={`${testId}-run`}
        >
          {running
            ? "Test running…"
            : !view
              ? "Run test now"
              : view.ok
                ? "Run again"
                : "Run test again"}
        </Button>
      </Flex>
      {view && (
        <Text color="fg.muted" fontSize="xs" mt={1}>
          {running
            ? `Running since ${time(view.started)}`
            : `${dateTime(view.started)}${
                view.finished
                  ? `, took ${duration(view.started, view.finished)}`
                  : ""
              }`}
          {` · ${triggerLabel(view.trigger)}`}
        </Text>
      )}
      {running && current && (
        <Text fontSize="xs" color="blue.600" mt={1} wordBreak="break-word">
          Now: {current.text}…
        </Text>
      )}
      {view && !running && summary && (
        <Text fontSize="xs" mt={1} wordBreak="break-word">
          {summary}
        </Text>
      )}
      {view && !running && view.error && (
        <Text
          fontSize="xs"
          color="red.500"
          mt={1}
          wordBreak="break-word"
          data-testid="test-error"
        >
          {view.error}
        </Text>
      )}
      {view && !running && <Warnings list={warnings} />}
      {!running && next && (
        <Text fontSize="xs" color="fg.muted" mt={1} data-testid="test-next">
          {nextLabel(next)}
        </Text>
      )}
      {running && previous && (
        <Text fontSize="xs" color="fg.muted" mt={1}>
          Previous result: {previous.ok ? "OK" : "failed"},{" "}
          {dateTime(previous.time)}
        </Text>
      )}
      {hasDetails && (
        <Button
          size="xs"
          variant="plain"
          px={0}
          mt={1}
          h="auto"
          color="fg.muted"
          textDecoration="underline"
          onClick={() => setOpen(!shown)}
          data-testid={`${testId}-details`}
        >
          {shown ? "Hide steps and details" : "Show steps and details"}
        </Button>
      )}
      {view && shown && (
        <Stack gap={3} mt={2} pt={3} borderTopWidth="1px" fontSize="xs">
          {view.steps.length > 0 ? (
            <StepList steps={view.steps} />
          ) : (
            <Text color="fg.muted">
              No step log (this result is from before step logs were kept).
            </Text>
          )}
          {!running && details}
        </Stack>
      )}
    </Box>
  );
};

const dbSummary = (r: VerifyRecord) => {
  const list = r.results || [];
  const ok = list.filter((x) => x.ok).length;
  const snaps = r.snapshots?.length
    ? r.snapshots
    : [
        {
          plan: r.plan,
          snapshot_id: r.snapshot_id,
          snapshot_time: r.snapshot_time,
        },
      ];
  const head = snaps
    .map(
      (x) =>
        `Snapshot ${x.snapshot_id.slice(0, 8)} of plan ${x.plan} from ${dateTime(
          x.snapshot_time,
        )}`,
    )
    .join(", ");
  if (!list.length) return head;
  return `${head}: ${ok} of ${list.length} ${
    list.length === 1 ? "database" : "databases"
  } restored and matching.`;
};

const fileSummary = (r: RestoreTestRecord) => {
  const list = r.files || [];
  const ok = list.filter((x) => x.ok).length;
  const head = `Snapshot ${r.snapshot_id.slice(0, 8)}${
    r.snapshot_time ? ` from ${dateTime(r.snapshot_time)}` : ""
  }`;
  if (!list.length) return head;
  return `${head}: ${ok} of ${list.length} sample files restored with the right size.`;
};

export const RestoreTests = ({
  app,
  database,
  plans,
}: {
  app: string;
  database?: boolean; // a plan dumps the app's databases
  plans?: string[]; // plans for file restore tests
}) => {
  const planList = plans || [];
  const key = planList.join(",");
  const [res, setRes] = useState<Results[] | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [how, setHow] = useState(false);
  const load = useCallback(() => {
    const ps = key ? key.split(",") : [""];
    Promise.all(ps.map((p) => infraApi.results(app, p)))
      .then(setRes)
      .catch(() => setRes(null));
  }, [app, key]);
  const running = (res || []).some(
    (r) => !!r.live_database_test?.running || !!r.live_file_test?.running,
  );
  useEffect(() => {
    load();
    // Faster while a test runs, so each step shows up as it happens.
    const t = setInterval(load, running ? 1500 : 5000);
    return () => clearInterval(t);
  }, [load, running]);

  const start = async (kind: string, fn: () => Promise<unknown>) => {
    setBusy(kind);
    try {
      await fn();
      load();
    } catch (e) {
      alerts.error(errMsg(e));
    } finally {
      setBusy(null);
    }
  };

  if (!database && !planList.length) return null;
  const first = res?.[0];
  const dbRec = first?.database_restore_tests?.[0];
  const dbView = pickView<VerifyRecord>(first?.live_database_test, dbRec);
  return (
    <Stack
      gap={3}
      p={3}
      borderWidth="1px"
      borderRadius="md"
      bg="bg.subtle"
      data-testid="restore-tests"
    >
      <Box>
        <Text fontWeight="semibold">Restore tests</Text>
        <Text fontSize="xs" color="fg.muted" data-testid="restore-tests-info">
          Checks that the backups of this app can really be restored. The tests
          run automatically; a test never touches your running apps or their
          live data.{" "}
          <Button
            size="xs"
            variant="plain"
            px={0}
            h="auto"
            textDecoration="underline"
            onClick={() => setHow(!how)}
            data-testid="restore-tests-how"
          >
            {how ? "Less" : "How it works"}
          </Button>
        </Text>
        {how && (
          <Stack
            as="ul"
            gap={0.5}
            pl={4}
            mt={1}
            fontSize="xs"
            color="fg.muted"
            listStyleType="disc"
          >
            {database && (
              <li>
                Database test: loads this app&apos;s dumps from the newest
                snapshots (its own plan or a shared database plan) into a
                throwaway container (same image, no network), checks that every
                database has the same tables as at backup time and deletes the
                container. SQLite copies are checked in a temporary folder.
              </li>
            )}
            {planList.length > 0 && (
              <li>
                File test: restores a few sample files of one plan into a
                temporary folder, checks their sizes and deletes the folder.
              </li>
            )}
            <li>
              Automatic: the database test runs after every backup with new
              dumps (at most about once a day), the file test on a fixed
              schedule (weekly by default). A failed test is repeated the next
              day. If reading from the storage only works on a later try, the
              test passes with a warning.
            </li>
          </Stack>
        )}
      </Box>
      {database && (
        <TestBlock<VerifyRecord>
          title="Database restore test"
          testId="db-test"
          view={dbView}
          previous={dbView?.running ? dbRec : undefined}
          summary={dbView?.record ? dbSummary(dbView.record) : undefined}
          details={
            dbView?.record?.results?.length ? (
              <Stack gap={2}>
                {dbView.record.results.map((r, i) => (
                  <DatabaseResult key={i} r={r} />
                ))}
              </Stack>
            ) : undefined
          }
          busy={busy === "db"}
          next={first?.next_database_test}
          onRun={() => start("db", () => infraApi.verify(app))}
        />
      )}
      {planList.map((plan, i) => {
        const r = res?.[i];
        const fileRec = r?.file_restore_tests?.[0];
        const fileView = pickView<RestoreTestRecord>(
          r?.live_file_test,
          fileRec,
        );
        return (
          <TestBlock<RestoreTestRecord>
            key={plan}
            title={`File restore test (plan ${plan})`}
            testId={i === 0 ? "file-test" : `file-test-${plan}`}
            view={fileView}
            previous={fileView?.running ? fileRec : undefined}
            summary={
              fileView?.record ? fileSummary(fileView.record) : undefined
            }
            details={
              fileView?.record?.files?.length ? (
                <FileResults files={fileView.record.files} />
              ) : undefined
            }
            busy={busy === "file:" + plan}
            next={r?.next_file_test}
            onRun={() =>
              start("file:" + plan, () => infraApi.restoreTest(plan))
            }
          />
        );
      })}
    </Stack>
  );
};
