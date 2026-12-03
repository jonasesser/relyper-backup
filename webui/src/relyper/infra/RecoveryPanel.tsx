// relyper: guided recovery of one app. Step 1 restores the latest snapshot
// into a new staging directory (never on top of live data); step 2 is the
// runbook with the exact commands to put the data back on the Docker host
// in the right order. Replacing production data stays a manual step. The
// databases in the dumps can be chosen; single databases are loaded with
// their users and leave the other databases of their server alone.
import React, { useEffect, useState } from "react";
import { Badge, Box, Code, Flex, Stack, Text } from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { RecoveryGuide, StageResult, infraApi } from "./infraApi";
import { AppSourceView } from "./AppSource";

const errMsg = (e: any) => e?.message || String(e);

export const RecoveryPanel = ({ app }: { app: string }) => {
  const [guide, setGuide] = useState<RecoveryGuide | null>(null);
  const [stage, setStage] = useState<StageResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // off holds the databases not to load; all are loaded by default.
  const [off, setOff] = useState<string[]>([]);

  const all = (guide?.databases || []).map((d) => d.key);
  const chosen = all.filter((k) => !off.includes(k));
  const query = off.length > 0 && chosen.length > 0 ? chosen : undefined;
  const queryKey = (query || []).join(",");

  useEffect(() => {
    infraApi
      .recoveryGuide(app, stage?.target, query)
      .then(setGuide)
      .catch((e) => setError(errMsg(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [app, stage?.target, queryKey]);

  // With no database chosen the guide loads none.
  const steps = (guide?.steps || []).filter(
    (s) =>
      !(
        off.length > 0 &&
        chosen.length === 0 &&
        s.title.startsWith("Load the")
      ),
  );
  const toggle = (key: string, on: boolean) =>
    setOff(on ? off.filter((k) => k !== key) : [...off, key]);

  const doStage = async () => {
    setBusy(true);
    setError(null);
    try {
      setStage(await infraApi.stageRestore(app));
    } catch (e) {
      setError(errMsg(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Stack
      gap={3}
      fontSize="sm"
      borderWidth="1px"
      borderRadius="md"
      p={3}
      wordBreak="break-word"
      data-testid="recovery-panel"
    >
      <Text fontWeight="medium">Restore this app</Text>
      <Text color="fg.muted">
        First restore the latest snapshot into a new staging directory. Nothing
        in production changes. Then follow the steps below on the Docker host.
      </Text>
      <Box>
        <Button
          size="sm"
          variant="outline"
          loading={busy}
          onClick={doStage}
          disabled={!!stage}
          data-testid="stage-restore"
        >
          1. Restore to staging
        </Button>
      </Box>
      {stage && (
        <Text data-testid="stage-result">
          Restoring snapshot {stage.snapshot_id.slice(0, 8)} (
          {new Date(stage.snapshot_time).toLocaleString()}) of plan {stage.plan}{" "}
          into <Code>{stage.target}</Code>. Progress is in the operation list of
          the plan.
        </Text>
      )}
      {error && <Text color="red.500">{error}</Text>}
      {guide && (
        <Stack gap={2} data-testid="recovery-guide">
          <Text>
            Start order: <b>{guide.order.join(" → ")}</b>
          </Text>
          {(guide.databases || []).length > 0 && (
            <Stack gap={1} data-testid="recovery-databases">
              <Text fontWeight="medium">Databases to load</Text>
              {guide.databases!.map((d) => (
                <Flex key={d.key} gap={2} align="center" wrap="wrap">
                  <Checkbox
                    size="sm"
                    checked={!off.includes(d.key)}
                    onCheckedChange={(e) => toggle(d.key, !!e.checked)}
                    data-testid={`recovery-db-${d.key}`}
                  >
                    <b>{d.single ? d.name : "whole server"}</b>
                  </Checkbox>
                  <Text color="fg.muted">{d.service}</Text>
                  <Badge colorPalette="blue">{d.engine}</Badge>
                  {(d.users || []).length > 0 && (
                    <Text color="fg.muted">users {d.users!.join(", ")}</Text>
                  )}
                  {d.plan && <Badge colorPalette="green">{d.plan}</Badge>}
                </Flex>
              ))}
            </Stack>
          )}
          {steps.map((s, i) => (
            <Box key={s.title}>
              <Text fontWeight="medium">
                {i + 2}. {s.title}
              </Text>
              {s.detail && <Text color="fg.muted">{s.detail}</Text>}
              {(s.commands || []).length > 0 && (
                <Code
                  display="block"
                  whiteSpace="pre-wrap"
                  wordBreak="break-all"
                  p={2}
                  mt={1}
                  fontSize="xs"
                >
                  {(s.commands || []).join("\n")}
                </Code>
              )}
            </Box>
          ))}
          <AppSourceView source={guide.source} />
          {(guide.notes || [])
            .filter((n) => !n.startsWith("Source: "))
            .map((n) => (
              <Text key={n} color="orange.500">
                {n}
              </Text>
            ))}
        </Stack>
      )}
    </Stack>
  );
};

export default RecoveryPanel;
