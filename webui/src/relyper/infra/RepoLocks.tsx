// relyper #101: show the restic locks of a repository and remove locks that
// no running process holds any more. A forget, prune or check waits for
// such a lock (restic only treats a lock of another host as dead after 30
// minutes without refresh).
import React, { useState } from "react";
import { Badge, Box, Flex, Stack, Text } from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import { alerts } from "../../components/common/Alerts";
import { infraApi, RepoLock, RepoLocks } from "./infraApi";

const ownerText: Record<RepoLock["owner"], string> = {
  this_container: "Relyper Backup, working now",
  earlier_container: "Earlier container of this Relyper Backup (gone)",
  other_computer: "Another computer or program",
};

const ownerColor: Record<RepoLock["owner"], string> = {
  this_container: "blue",
  earlier_container: "orange",
  other_computer: "red",
};

const age = (min: number) =>
  min < 1
    ? "less than a minute"
    : min < 120
      ? `${Math.round(min)} min`
      : `${Math.round(min / 60)} h`;

const LockRow = ({ l }: { l: RepoLock }) => (
  <Box
    borderWidth="1px"
    borderRadius="md"
    p={2}
    fontSize="xs"
    data-testid="repo-lock"
  >
    <Flex gap={2} wrap="wrap" align="center">
      <Badge colorPalette={ownerColor[l.owner]}>{ownerText[l.owner]}</Badge>
      <Text>{l.exclusive ? "exclusive" : "shared"}</Text>
    </Flex>
    <Text mt={1} wordBreak="break-word">
      Host {l.host} · process {l.pid}
      {l.user ? ` · user ${l.user}` : ""}
    </Text>
    <Text color="fg.muted">
      Created {new Date(l.created).toLocaleString()} ({age(l.age_minutes)} ago)
    </Text>
  </Box>
);

export const RepoLocksPanel = ({ repo }: { repo: string }) => {
  const [state, setState] = useState<RepoLocks | null>(null);
  const [loading, setLoading] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = async () => {
    setLoading(true);
    setError(null);
    setConfirm(false);
    try {
      setState(await infraApi.repoLocks(repo));
    } catch (e: any) {
      setError(e?.message || String(e));
    } finally {
      setLoading(false);
    }
  };

  const remove = async () => {
    if (!state?.token) return;
    setRemoving(true);
    try {
      const res = await infraApi.removeRepoLocks(repo, state.token);
      alerts.success(res.message);
      await load();
    } catch (e: any) {
      setError(e?.message || String(e));
      setConfirm(false);
    } finally {
      setRemoving(false);
    }
  };

  return (
    <Stack gap={2} data-testid={`repo-locks-${repo}`}>
      <Flex gap={2} wrap="wrap" align="center">
        <Button
          size="xs"
          variant="outline"
          loading={loading}
          onClick={load}
          data-testid={`repo-locks-check-${repo}`}
        >
          {state ? "Check locks again" : "Check locks"}
        </Button>
        {!state && (
          <Text fontSize="xs" color="fg.muted">
            When a cleanup (forget) or check fails or waits with “repository is
            already locked”, look here.
          </Text>
        )}
      </Flex>
      {error && (
        <Text fontSize="xs" color="red.500" wordBreak="break-word">
          {error}
        </Text>
      )}
      {state && state.locks.length === 0 && (
        <Text fontSize="xs" color="fg.muted">
          The repository has no locks. Nothing waits.
        </Text>
      )}
      {state && state.locks.length > 0 && (
        <Stack gap={2}>
          <Text fontSize="xs">
            {state.locks.length === 1
              ? "1 lock in the repository:"
              : `${state.locks.length} locks in the repository:`}
          </Text>
          {state.locks.map((l, i) => (
            <LockRow key={i} l={l} />
          ))}
          {!state.can_remove && state.reason && (
            <Text fontSize="xs" color="fg.muted">
              {state.reason}
            </Text>
          )}
          {state.can_remove &&
            (confirm ? (
              <Stack
                gap={2}
                borderWidth="1px"
                borderColor="red.500"
                borderRadius="md"
                p={2}
                data-testid={`repo-locks-confirm-${repo}`}
              >
                <Text fontSize="xs">
                  Remove all {state.locks.length} lock(s) shown above? Snapshots
                  and data are not touched; waiting cleanups and checks continue
                  right after.
                </Text>
                {state.warning && (
                  <Text fontSize="xs" color="red.500">
                    {state.warning}
                  </Text>
                )}
                <Flex gap={2} wrap="wrap">
                  <Button
                    size="xs"
                    colorPalette="red"
                    loading={removing}
                    onClick={remove}
                    data-testid={`repo-locks-remove-${repo}`}
                  >
                    Yes, remove
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    disabled={removing}
                    onClick={() => setConfirm(false)}
                  >
                    Cancel
                  </Button>
                </Flex>
              </Stack>
            ) : (
              <Box>
                <Button
                  size="xs"
                  variant="outline"
                  colorPalette="red"
                  onClick={() => setConfirm(true)}
                  data-testid={`repo-locks-ask-${repo}`}
                >
                  Remove stale lock
                </Button>
              </Box>
            ))}
        </Stack>
      )}
    </Stack>
  );
};
