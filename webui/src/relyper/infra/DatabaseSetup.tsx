// relyper: step 2 of the setup wizard for "Databases only": every database
// server with its databases, their sizes and the apps that use them. Each
// database (or a whole Redis server) gets a checkbox and a plan; databases
// with the same plan name end up in one database plan.
import React, { useState } from "react";
import {
  Badge,
  Box,
  Flex,
  Input,
  NativeSelect,
  Stack,
  Text,
} from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { DatabaseChoice, DatabaseServer } from "./infraApi";
import { formatBytes } from "./format";
import { GuardOutdatedBadge } from "./GuardOutdated";

export type DbSelection = Record<string, { on: boolean; plan: string }>;

export const ALL = "*";

const slug = (s: string) =>
  s
    .trim()
    .toLowerCase()
    .replace(/\s+/g, "-")
    .replace(/[^a-z0-9_.-]/g, "")
    .slice(0, 40);

export const planName = (name: string) => slug(name);

const serverKey = (s: DatabaseServer) => `${s.app}|${s.service}`;

// rows lists the selectable units of a server: its databases, or the whole
// server when it has no single databases (Redis) or could not be read.
const rows = (s: DatabaseServer) =>
  s.per_database && (s.databases || []).length > 0
    ? (s.databases || []).map((d) => d.name)
    : s.error
      ? []
      : [ALL];

export const initialSelection = (servers: DatabaseServer[]): DbSelection => {
  const sel: DbSelection = {};
  servers.forEach((s) => {
    const inPlan = (s.plans || []).length > 0;
    rows(s).forEach((db) => {
      const d = s.databases?.find((x) => x.name === db);
      sel[`${serverKey(s)}|${db}`] = {
        on: !inPlan && !(d?.plans || []).length,
        plan: planName(s.app_name),
      };
    });
  });
  return sel;
};

// toChoices turns the selection into plan choices. A server whose databases
// are all chosen for the same plan is chosen as a whole, so databases
// created later are dumped too.
export const toChoices = (
  servers: DatabaseServer[],
  sel: DbSelection,
): DatabaseChoice[] => {
  const out: DatabaseChoice[] = [];
  servers.forEach((s) => {
    const all = rows(s);
    const single = all.filter(
      (db) => db === ALL || s.databases?.find((d) => d.name === db)?.single,
    );
    const on = single.filter((db) => sel[`${serverKey(s)}|${db}`]?.on);
    if (on.length === 0) return;
    const plans = new Set(on.map((db) => sel[`${serverKey(s)}|${db}`].plan));
    if (on.length === single.length && plans.size === 1) {
      out.push({
        plan: [...plans][0],
        app: s.app,
        service: s.service,
        database: ALL,
      });
      return;
    }
    on.forEach((db) =>
      out.push({
        plan: sel[`${serverKey(s)}|${db}`].plan,
        app: s.app,
        service: s.service,
        database: db,
      }),
    );
  });
  return out;
};

const objectsLabel = (engine: string, n: number) => {
  const unit =
    engine === "mongodb" ? "collection" : engine === "redis" ? "key" : "table";
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
};

const size = (n: number) => (n < 0 ? "size unknown" : formatBytes(n));

export const DatabaseSetup = ({
  servers,
  sel,
  setSel,
  plans,
  setPlans,
  guardOutdated,
}: {
  guardOutdated?: boolean;
  servers: DatabaseServer[];
  sel: DbSelection;
  setSel: (s: DbSelection) => void;
  plans: string[];
  setPlans: (p: string[]) => void;
}) => {
  const [newPlan, setNewPlan] = useState("");
  const set = (key: string, v: Partial<{ on: boolean; plan: string }>) =>
    setSel({ ...sel, [key]: { ...sel[key], ...v } });
  const setAll = (on: boolean) => {
    const next: DbSelection = {};
    Object.keys(sel).forEach((k) => (next[k] = { ...sel[k], on }));
    setSel(next);
  };
  const planSelect = (key: string, testid: string) => (
    <NativeSelect.Root size="xs" width="auto" flexShrink={0}>
      <NativeSelect.Field
        value={sel[key]?.plan || ""}
        onChange={(e) => set(key, { plan: e.target.value, on: true })}
        data-testid={testid}
        aria-label="plan"
      >
        {plans.map((p) => (
          <option key={p} value={p}>
            plan db-{p}
          </option>
        ))}
      </NativeSelect.Field>
      <NativeSelect.Indicator />
    </NativeSelect.Root>
  );

  if (servers.length === 0) {
    return <Text color="fg.muted">No database servers found.</Text>;
  }
  return (
    <Stack gap={2} data-testid="setup-databases">
      {guardOutdated && (
        <Flex>
          <GuardOutdatedBadge />
        </Flex>
      )}
      <Flex gap={2} wrap="wrap" align="center">
        <Button size="xs" variant="outline" onClick={() => setAll(true)}>
          Select all
        </Button>
        <Button size="xs" variant="outline" onClick={() => setAll(false)}>
          Select none
        </Button>
        <Input
          size="xs"
          width="150px"
          placeholder="new plan name"
          value={newPlan}
          onChange={(e) => setNewPlan(e.target.value)}
          data-testid="setup-new-plan"
        />
        <Button
          size="xs"
          variant="outline"
          disabled={!/^[a-z0-9][a-z0-9_.-]*$/.test(slug(newPlan))}
          onClick={() => {
            const p = slug(newPlan);
            if (!plans.includes(p)) setPlans([...plans, p]);
            setNewPlan("");
          }}
          data-testid="setup-add-plan"
        >
          Add plan
        </Button>
      </Flex>
      {servers.map((s) => {
        const k = serverKey(s);
        const units = rows(s);
        return (
          <Box
            key={k}
            borderWidth="1px"
            borderRadius="md"
            px={3}
            py={2}
            wordBreak="break-word"
            data-testid={`setup-server-${s.app_name}-${s.service}`}
          >
            <Flex gap={2} align="center" wrap="wrap">
              <Text fontWeight="semibold">{s.app_name}</Text>
              <Text color="fg.muted">{s.service}</Text>
              <Badge colorPalette="blue">{s.engine}</Badge>
              {!s.error && <Text color="fg.muted">{size(s.bytes)}</Text>}
              {(s.plans || []).map((p) => (
                <Badge key={p} colorPalette="green">
                  in plan {p}
                </Badge>
              ))}
              {(s.used_by || []).length > 0 && (
                <Text color="fg.muted">used by {s.used_by!.join(", ")}</Text>
              )}
            </Flex>
            {s.error && <Text color="orange.500">{s.error}</Text>}
            <Stack gap={1} mt={units.length ? 1 : 0}>
              {units.map((db) => {
                const key = `${k}|${db}`;
                const d = s.databases?.find((x) => x.name === db);
                const whole = db === ALL;
                const blocked = !whole && d && !d.single;
                return (
                  <Flex
                    key={key}
                    gap={2}
                    align="center"
                    wrap="wrap"
                    pl={{ base: 0, md: 2 }}
                  >
                    <Checkbox
                      size="sm"
                      checked={!!sel[key]?.on && !blocked}
                      disabled={!!blocked}
                      onCheckedChange={(e) => set(key, { on: !!e.checked })}
                      data-testid={`setup-db-${s.app_name}-${s.service}-${whole ? "all" : db}`}
                    >
                      {whole ? "all data" : <b>{d?.label || db}</b>}
                    </Checkbox>
                    {d && (
                      <Text color="fg.muted">
                        {size(d.bytes)}
                        {d.objects >= 0 &&
                          ` · ${objectsLabel(s.engine, d.objects)}`}
                      </Text>
                    )}
                    {(d?.used_by || []).length > 0 && (
                      <Badge colorPalette="purple">
                        used by {d!.used_by!.join(", ")}
                      </Badge>
                    )}
                    {(d?.users || []).length > 0 && (
                      <Text color="fg.muted">users {d!.users!.join(", ")}</Text>
                    )}
                    {(d?.plans || []).map((p) => (
                      <Badge key={p} colorPalette="green">
                        in plan {p}
                      </Badge>
                    ))}
                    {blocked ? (
                      <Text color="fg.muted">only with the whole server</Text>
                    ) : (
                      planSelect(
                        key,
                        `setup-plan-${s.app_name}-${s.service}-${whole ? "all" : db}`,
                      )
                    )}
                  </Flex>
                );
              })}
            </Stack>
          </Box>
        );
      })}
    </Stack>
  );
};
