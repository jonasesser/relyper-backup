// Relyper-owned: where the operator's notifications go, with a test button
// that shows the mail server's answer.
import React, { useEffect, useState } from "react";
import { Badge, Flex, Stack, Text } from "@chakra-ui/react";
import { Button } from "../../components/ui/button";
import { SectionCard } from "../../components/common/SectionCard";
import { infraApi, NotificationResult, NotificationStatus } from "./infraApi";

const Row = ({ label, value }: { label: string; value: string }) => (
  <Flex gap={2} wrap="wrap" fontSize="sm">
    <Text color="fg.muted" minW="110px">
      {label}
    </Text>
    <Text wordBreak="break-word">{value}</Text>
  </Flex>
);

export const Notifications = () => {
  const [st, setSt] = useState<NotificationStatus | null>(null);
  const [results, setResults] = useState<NotificationResult[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let live = true;
    infraApi
      .notifications()
      .then((r) => live && setSt(r))
      .catch((e) => live && setError(e?.message || String(e)));
    return () => {
      live = false;
    };
  }, []);

  const test = async () => {
    setBusy(true);
    setError(null);
    setResults(null);
    try {
      setResults((await infraApi.testNotifications()).results);
    } catch (e: any) {
      setError(e?.message || String(e));
    } finally {
      setBusy(false);
    }
  };

  const mail = !!st && st.emails.length > 0 && !st.mail_error;
  const configured = mail || !!st?.other_targets;
  return (
    <SectionCard
      title="Notifications"
      description="Messages about failed or overdue backups, failed restore tests and low storage."
    >
      <Stack gap={3} data-testid="notifications-card">
        {st && (
          <>
            <Flex gap={2} wrap="wrap">
              <Badge colorPalette={mail ? "green" : "gray"}>
                {mail ? "E-mail on" : "E-mail off"}
              </Badge>
              {st.other_targets > 0 && (
                <Badge colorPalette="green">
                  {st.other_targets} other target
                  {st.other_targets > 1 ? "s" : ""}
                </Badge>
              )}
            </Flex>
            {st.emails.length > 0 && (
              <Row label="Recipients" value={st.emails.join(", ")} />
            )}
            {st.mail_server && (
              <Row label="Mail server" value={st.mail_server} />
            )}
            {st.from && <Row label="Sender" value={st.from} />}
            {configured && (
              <Row
                label="Successes"
                value={
                  st.success_too
                    ? "Successful backups are reported too"
                    : "Only problems are reported"
                }
              />
            )}
            {st.mail_error && (
              <Text fontSize="sm" color="red.500" wordBreak="break-word">
                {st.mail_error}
              </Text>
            )}
            {st.emails.length === 0 && !st.mail_error && (
              <Text fontSize="sm" color="fg.muted">
                To get e-mails, set RELYPER_NOTIFY_EMAIL (your address)
                {st.mail_server
                  ? ""
                  : " and SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASS and SMTP_FROM"}{" "}
                in the environment of Relyper Backup and restart it.
              </Text>
            )}
            <Flex>
              <Button
                size="sm"
                colorPalette="blue"
                loading={busy}
                disabled={!configured}
                onClick={test}
                data-testid="notifications-test"
              >
                Send test message
              </Button>
            </Flex>
          </>
        )}
        {results?.map((r) => (
          <Stack key={r.target} gap={1} data-testid="notifications-result">
            <Flex gap={2} wrap="wrap" align="center">
              <Badge colorPalette={r.ok ? "green" : "red"}>
                {r.ok ? "Sent" : "Failed"}
              </Badge>
              <Text fontSize="sm" wordBreak="break-word">
                {r.target}
              </Text>
            </Flex>
            {r.error && (
              <Text fontSize="sm" color="red.500" wordBreak="break-word">
                {r.error}
              </Text>
            )}
          </Stack>
        ))}
        {error && (
          <Text fontSize="sm" color="red.500" wordBreak="break-word">
            {error}
          </Text>
        )}
      </Stack>
    </SectionCard>
  );
};
