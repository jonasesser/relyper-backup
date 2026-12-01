// relyper: what a plan backs up, shown on the plan page. Plan paths are host
// paths such as /var/lib/docker/volumes/<hash>/_data; the Infrastructure API
// says which app, service and volume each one is. Without it (no Docker,
// older backend) the configured paths are shown as they are.
import React, { useEffect, useState } from "react";
import { Badge, Box, Flex, Text } from "@chakra-ui/react";
import { Plan } from "../../../gen/ts/v1/config_pb";
import { Button } from "../../components/ui/button";
import {
  infraApi,
  PlanContents as Contents,
  PlanDatabase,
  PlanPath,
} from "../infra/infraApi";

const kindLabel: Record<PlanPath["kind"], string> = {
  data: "data",
  easypanel_service: "Easypanel service folder",
  dumps: "database dumps",
  inventory: "recovery report",
  deployment: "deployment files",
  other: "path",
};

// Anonymous volumes are named by a 64 character hash.
const shortName = (n?: string) =>
  n && /^[0-9a-f]{40,}$/.test(n) ? n.slice(0, 12) + "…" : n;

const fallback = (plan: Plan): Contents => ({
  plan: plan.id,
  paths: plan.paths.map((p) => ({ path: p, kind: "other" })),
  excludes: [...plan.excludes, ...plan.iexcludes],
});

const dbLabel = (d: PlanDatabase) => {
  const what =
    d.database === "*"
      ? "all databases" +
        (d.except?.length ? ` except ${d.except.join(", ")}` : "")
      : d.database;
  return d.service ? `${d.service} · ${what}` : what;
};

const PathRow = ({ p }: { p: PlanPath }) => {
  const title =
    p.kind === "data"
      ? [p.service, shortName(p.name)].filter(Boolean).join(" · ") +
        (p.container_path ? ` → ${p.container_path}` : "")
      : kindLabel[p.kind];
  return (
    <Box
      pl={2}
      py={1}
      borderLeftWidth="2px"
      borderColor="border"
      data-testid="plan-contents-path"
    >
      <Flex gap={2} align="center" wrap="wrap">
        <Text fontSize="sm" wordBreak="break-word">
          {title}
        </Text>
        {p.class && p.class !== "persistent" && (
          <Badge size="sm" variant="subtle">
            {p.class}
          </Badge>
        )}
        {p.excluded && (
          <Badge size="sm" colorPalette="orange" variant="subtle">
            excluded
          </Badge>
        )}
      </Flex>
      {p.kind !== "other" || title !== p.path ? (
        <Text
          fontSize="xs"
          color="fg.muted"
          fontFamily="mono"
          wordBreak="break-all"
        >
          {p.path}
        </Text>
      ) : null}
    </Box>
  );
};

export const PlanContents = ({ plan }: { plan: Plan }) => {
  const [data, setData] = useState<Contents | null>(null);
  const [open, setOpen] = useState(false);

  useEffect(() => {
    let live = true;
    setData(null);
    infraApi
      .planContents(plan.id)
      .then((c) => live && setData(c))
      .catch(() => live && setData(fallback(plan)));
    return () => {
      live = false;
    };
  }, [plan]);

  if (!data) return null;

  const apps: string[] = [];
  const byApp = new Map<string, { paths: PlanPath[]; dbs: PlanDatabase[] }>();
  const group = (app: string) => {
    if (!byApp.has(app)) {
      byApp.set(app, { paths: [], dbs: [] });
      apps.push(app);
    }
    return byApp.get(app)!;
  };
  const rest: PlanPath[] = [];
  for (const p of data.paths || []) {
    if (p.app) group(p.app).paths.push(p);
    else rest.push(p);
  }
  for (const d of data.databases || []) group(d.app || "").dbs.push(d);

  const volumes = (data.paths || []).filter((p) => p.kind === "data").length;
  const dbs = (data.databases || []).length;
  const others = rest.filter((p) => p.kind === "other").length;
  const named = apps.filter((a) => a !== "");
  const summary = [
    named.length && `${named.length} ${named.length === 1 ? "app" : "apps"}`,
    volumes && `${volumes} ${volumes === 1 ? "volume" : "volumes"}`,
    dbs && `${dbs} ${dbs === 1 ? "database server" : "database servers"}`,
    others && `${others} ${others === 1 ? "path" : "paths"}`,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <Box
      borderWidth="1px"
      borderColor="border"
      borderRadius="md"
      bg="bg.panel"
      px={{ base: 3, md: 4 }}
      py={3}
      mb={4}
      data-testid="plan-contents"
    >
      <Flex align="center" gap={2} wrap="wrap">
        <Text fontWeight="semibold">What this plan backs up</Text>
        <Box flex="1" />
        <Button
          size="xs"
          variant="ghost"
          onClick={() => setOpen(!open)}
          data-testid="plan-contents-toggle"
        >
          {open ? "Hide details" : "Show details"}
        </Button>
      </Flex>
      {summary && (
        <Text fontSize="sm" color="fg.muted">
          {summary}
        </Text>
      )}
      {named.length > 0 && (
        <Flex gap={1} wrap="wrap" mt={2}>
          {named.map((a) => (
            <Badge key={a} variant="outline">
              {a}
            </Badge>
          ))}
        </Flex>
      )}
      {!open && named.length === 0 && rest.length > 0 && (
        <Text fontSize="xs" fontFamily="mono" mt={1} wordBreak="break-all">
          {rest.map((p) => p.path).join(", ")}
        </Text>
      )}
      {open && (
        <Box mt={2}>
          {apps.map((a) => {
            const g = byApp.get(a)!;
            return (
              <Box key={a} mt={3} data-testid="plan-contents-app">
                <Text fontWeight="medium" fontSize="sm">
                  {a || "Databases"}
                </Text>
                {g.paths.map((p, i) => (
                  <PathRow key={p.path + i} p={p} />
                ))}
                {g.dbs.map((d, i) => (
                  <Box
                    key={"db" + i}
                    pl={2}
                    py={1}
                    borderLeftWidth="2px"
                    borderColor="border"
                  >
                    <Flex gap={2} align="center" wrap="wrap">
                      <Text fontSize="sm">{dbLabel(d)}</Text>
                      <Badge size="sm" variant="subtle" colorPalette="blue">
                        dump
                      </Badge>
                    </Flex>
                  </Box>
                ))}
              </Box>
            );
          })}
          {(rest.length > 0 || data.listed_files) && (
            <Box mt={3}>
              <Text fontWeight="medium" fontSize="sm">
                {named.length > 0 ? "Other" : "Paths"}
              </Text>
              {data.listed_files && (
                <Box pl={2} py={1} borderLeftWidth="2px" borderColor="border">
                  <Text fontSize="sm">{data.listed_files}</Text>
                </Box>
              )}
              {rest.map((p, i) => (
                <PathRow key={p.path + i} p={p} />
              ))}
            </Box>
          )}
          {(data.excludes || []).length > 0 && (
            <Box mt={3}>
              <Text fontWeight="medium" fontSize="sm">
                Excluded
              </Text>
              <Text fontSize="xs" fontFamily="mono" wordBreak="break-all">
                {data.excludes!.join(", ")}
              </Text>
            </Box>
          )}
        </Box>
      )}
    </Box>
  );
};
