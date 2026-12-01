// relyper: all restore tests in one list (#99), so a test stays findable
// after it passed and its app left the "needs attention" view.
import React, { useCallback, useEffect, useState } from "react";
import { Badge, Box, Flex, Stack, Text } from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import {
  infraApi,
  TestOverview,
  TestOverviewRow,
  TestSummary,
} from "./infraApi";
import {
  nextLabel,
  RestoreTests,
  statusAccent,
  TestStatus,
  triggerLabel,
  Warnings,
} from "./RestoreTests";

const dateTime = (s?: string) => (s ? new Date(s).toLocaleString() : "");
const errMsg = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Filter = "all" | "attention" | "ok";

const needsAttention = (r: TestOverviewRow) =>
  !r.running && (!r.last || !r.last.ok || !!r.last.warnings?.length);

// History shows the outcome of the earlier tests as small squares, newest
// left, so a storage that fails now and then stands out.
const History = ({ list }: { list: TestSummary[] }) => {
  if (!list.length) return null;
  return (
    <Flex gap={1} align="center" wrap="wrap" mt={1} data-testid="test-history">
      <Text fontSize="xs" color="fg.muted">
        Earlier:
      </Text>
      {list.slice(0, 14).map((h, i) => (
        <Box
          key={i}
          w="10px"
          h="10px"
          borderRadius="2px"
          bg={
            !h.ok ? "red.500" : h.warnings?.length ? "orange.400" : "green.500"
          }
          title={`${dateTime(h.time)}: ${
            !h.ok ? "failed" : h.warnings?.length ? "OK after retry" : "OK"
          } – ${h.error || h.summary}`}
        />
      ))}
    </Flex>
  );
};

const Row = ({
  row,
  onOpenApp,
}: {
  row: TestOverviewRow;
  onOpenApp?: (id: string, name: string) => void;
}) => {
  const [open, setOpen] = useState(false);
  const last = row.last;
  const title =
    row.kind === "database"
      ? `Database · ${row.name}`
      : `Files · plan ${row.name}`;
  return (
    <Box
      data-testid={`overview-${row.kind}-${row.target}`}
      fontSize="sm"
      borderWidth="1px"
      borderLeftWidth="4px"
      borderLeftColor={statusAccent(
        row.running,
        !!last,
        !!last?.ok,
        last?.warnings?.length,
      )}
      borderRadius="md"
      p={3}
      bg="bg.panel"
    >
      <Flex gap={2} align="center" justify="space-between" wrap="wrap">
        <Flex gap={2} align="center" wrap="wrap" minW={0}>
          <Text fontWeight="semibold" wordBreak="break-word">
            {title}
          </Text>
          <TestStatus
            running={row.running}
            ok={!!last?.ok}
            ran={!!last}
            warnings={last?.warnings?.length}
          />
        </Flex>
        <Button
          size="sm"
          variant="outline"
          onClick={() => setOpen(!open)}
          data-testid="overview-open"
        >
          {open ? "Close" : "Steps and run"}
        </Button>
      </Flex>
      {last && (
        <Text color="fg.muted" fontSize="xs" mt={1}>
          {dateTime(last.time)} · {triggerLabel(last.trigger)}
        </Text>
      )}
      {last && (
        <Text
          fontSize="xs"
          mt={1}
          wordBreak="break-word"
          color={last.ok ? undefined : "red.500"}
        >
          {row.running ? "Previous result: " : ""}
          {last.error || last.summary}
        </Text>
      )}
      <Warnings list={last?.warnings} />
      {!row.running && row.next && (
        <Text fontSize="xs" color="fg.muted" mt={1}>
          {nextLabel(row.next)}
        </Text>
      )}
      <History list={row.history} />
      {row.apps.length > 0 && (
        <Flex gap={1} align="center" wrap="wrap" mt={1} fontSize="xs">
          <Text color="fg.muted">
            {row.kind === "files" ? "Apps in this plan:" : "App:"}
          </Text>
          {row.apps.map((a) => (
            <Button
              key={a.id}
              size="xs"
              variant="plain"
              px={0}
              h="auto"
              textDecoration="underline"
              onClick={() => onOpenApp?.(a.id, a.name)}
              data-testid="overview-app"
            >
              {a.name}
            </Button>
          ))}
        </Flex>
      )}
      {open && (
        <Box mt={3}>
          {row.kind === "database" ? (
            <RestoreTests app={row.target} database />
          ) : (
            <RestoreTests app="" plans={[row.target]} />
          )}
        </Box>
      )}
    </Box>
  );
};

export const RestoreTestOverview = ({
  onOpenApp,
}: {
  onOpenApp?: (id: string, name: string) => void;
}) => {
  const [ov, setOv] = useState<TestOverview | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [filter, setFilter] = useState<Filter>("all");
  const load = useCallback(() => {
    infraApi
      .restoreTests()
      .then((o) => {
        setOv(o);
        setError(null);
      })
      .catch((e) => setError(errMsg(e)));
  }, []);
  const running = (ov?.tests || []).some((t) => t.running);
  useEffect(() => {
    load();
    const t = setInterval(load, running ? 5000 : 30000);
    return () => clearInterval(t);
  }, [load, running]);

  const tests = ov?.tests || [];
  const count = (f: (r: TestOverviewRow) => boolean) => tests.filter(f).length;
  const shown = tests.filter((r) =>
    filter === "attention"
      ? needsAttention(r)
      : filter === "ok"
        ? !!r.last?.ok && !r.last.warnings?.length
        : true,
  );
  const chip = (f: Filter, label: string, n: number, color: string) => (
    <Badge
      as="button"
      colorPalette={color}
      variant={filter === f ? "solid" : "subtle"}
      cursor="pointer"
      minH={{ base: "32px", md: "auto" }}
      aria-pressed={filter === f}
      onClick={() => setFilter(f)}
      data-testid={`overview-filter-${f}`}
    >
      {label} ({n})
    </Badge>
  );
  return (
    <Stack gap={3} data-testid="restore-test-overview">
      <Box>
        <Text fontWeight="semibold">Restore tests</Text>
        <Text fontSize="xs" color="fg.muted">
          Every test restores data from the backup into a throwaway container or
          a temporary folder and checks it; your running apps and their live
          data are never touched.{" "}
          {ov && ov.interval_days > 0
            ? `They run by themselves: the database test after every backup with new dumps (at most every ${ov.retest_hours} hours), the file test every ${ov.interval_days} days. A failed test is repeated after ${ov.retest_hours} hours.`
            : ov
              ? "Automatic tests are turned off (RELYPER_VERIFY_INTERVAL_DAYS=0); start them here."
              : ""}
        </Text>
      </Box>
      {error && (
        <Text color="red.500" fontSize="sm">
          {error}
        </Text>
      )}
      {ov && (
        <Flex gap={2} wrap="wrap">
          {chip("all", "All", tests.length, "gray")}
          {chip("attention", "Needs attention", count(needsAttention), "red")}
          {chip(
            "ok",
            "OK",
            count((r) => !!r.last?.ok && !r.last.warnings?.length),
            "green",
          )}
        </Flex>
      )}
      {ov && shown.length === 0 && (
        <Text fontSize="sm" color="fg.muted">
          {tests.length === 0
            ? "No restore tests yet: they start once a plan has a snapshot."
            : "No test in this view."}
        </Text>
      )}
      {shown.map((r) => (
        <Row key={r.kind + ":" + r.target} row={r} onOpenApp={onOpenApp} />
      ))}
    </Stack>
  );
};
