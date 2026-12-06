// relyper #114: check that the repository password the operator keeps (the
// main key, e.g. in a password manager) opens the repository. The server
// tests it read-only with restic and never stores or returns it; only the
// time and result of the latest check are shown.
import React, { useEffect, useState } from "react";
import { Badge, Box, Flex, Stack, Text } from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import { PasswordInput } from "../../components/ui/password-input";
import { infraApi, KeyCheck } from "./infraApi";

const fmt = (iso?: string) => (iso ? new Date(iso).toLocaleString() : "");

const keyText = (c: KeyCheck) => {
  const parts: string[] = [];
  if (c.key_id) parts.push(`key ${c.key_id}`);
  if (c.key_user) parts.push(`user ${c.key_user}`);
  if (c.key_host) parts.push(`host ${c.key_host}`);
  if (c.key_created) parts.push(`created ${fmt(c.key_created)}`);
  return parts.join(" · ");
};

const Result = ({ c, fresh }: { c: KeyCheck; fresh: boolean }) => (
  <Stack gap={1} data-testid="repo-key-result">
    <Flex gap={2} wrap="wrap" align="center">
      <Badge colorPalette={c.ok ? "green" : "red"}>
        {c.ok ? "Opens the repository" : "Does not open the repository"}
      </Badge>
      {c.ok && c.same_as_server === true && (
        <Badge colorPalette="blue">Same key as Relyper Backup</Badge>
      )}
      {c.ok && c.same_as_server === false && (
        <Badge colorPalette="orange">Another key</Badge>
      )}
      <Text fontSize="xs" color="fg.muted">
        {fresh ? "Checked just now" : `Last checked ${fmt(c.at)}`}
      </Text>
    </Flex>
    <Text fontSize="sm" color={c.ok ? undefined : "red.500"}>
      {c.message}
    </Text>
    {c.ok && keyText(c) && (
      <Text fontSize="xs" color="fg.muted" wordBreak="break-word">
        {keyText(c)}
        {c.keys && c.keys > 1 ? ` (${c.keys} keys in the repository)` : ""}
      </Text>
    )}
  </Stack>
);

export const RepoKeyCheck = ({ repo }: { repo: string }) => {
  const [last, setLast] = useState<KeyCheck | null>(null);
  const [fresh, setFresh] = useState(false);
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let live = true;
    setLast(null);
    setFresh(false);
    setOpen(false);
    setPassword("");
    setError(null);
    infraApi
      .repoKeyCheck(repo)
      .then((r) => live && setLast(r.last_check))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [repo]);

  const check = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!password) return;
    setBusy(true);
    setError(null);
    try {
      const res = await infraApi.checkRepoKey(repo, password);
      setLast(res);
      setFresh(true);
      setOpen(false);
    } catch (err: any) {
      setError(err?.message || String(err));
    } finally {
      setPassword("");
      setBusy(false);
    }
  };

  return (
    <Box
      borderWidth="1px"
      borderRadius="md"
      p={3}
      mb={4}
      data-testid={`repo-key-${repo}`}
    >
      <Stack gap={2}>
        <Flex gap={2} wrap="wrap" align="center">
          <Text fontWeight="semibold" fontSize="sm">
            Repository key
          </Text>
          <Box flex="1" />
          {!open && (
            <Button
              size="xs"
              variant="outline"
              onClick={() => {
                setOpen(true);
                setError(null);
              }}
              data-testid={`repo-key-open-${repo}`}
            >
              Check key
            </Button>
          )}
        </Flex>
        {last ? (
          <Result c={last} fresh={fresh} />
        ) : (
          !open && (
            <Text fontSize="xs" color="fg.muted">
              Not checked yet. Check the password you keep for this repository
              (e.g. in your password manager): without it, the backups cannot be
              restored on another server.
            </Text>
          )
        )}
        {open && (
          <form onSubmit={check}>
            <Stack gap={2}>
              <Text fontSize="xs" color="fg.muted">
                Paste the repository password. The server tests it read-only
                against the repository and does not store it.
              </Text>
              <PasswordInput
                size="sm"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                name="relyper-repo-key-check"
                autoComplete="off"
                data-lpignore="true"
                aria-label="Repository password"
                data-testid={`repo-key-input-${repo}`}
              />
              <Flex gap={2} wrap="wrap">
                <Button
                  size="xs"
                  type="submit"
                  colorPalette="blue"
                  loading={busy}
                  disabled={!password}
                  data-testid={`repo-key-check-${repo}`}
                >
                  Check
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  disabled={busy}
                  onClick={() => {
                    setOpen(false);
                    setPassword("");
                    setError(null);
                  }}
                >
                  Cancel
                </Button>
              </Flex>
              {busy && (
                <Text fontSize="xs" color="fg.muted">
                  Opening the repository; on slow storage this takes a moment.
                </Text>
              )}
            </Stack>
          </form>
        )}
        {error && (
          <Text fontSize="xs" color="red.500" wordBreak="break-word">
            {error}
          </Text>
        )}
      </Stack>
    </Box>
  );
};
