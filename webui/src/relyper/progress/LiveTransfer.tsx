// relyper: live transfer figures of a running backup (upload speed, bytes
// that reached the storage, restic's read speed, elapsed and remaining
// time). The values come with every operation update over the existing
// operation event stream (about once a second); the server measures them in
// internal/relyper/livetransfer. "Sent" is only shown when the server could
// measure it (Linux); it is never estimated.
import React from "react";
import { Box, SimpleGrid, Text } from "@chakra-ui/react";
import { BackupProgressStatusEntry } from "../../../gen/ts/v1/restic_pb";
import { formatBytes } from "../../lib/formatting";
import {
  IDLE_WARN_SECONDS,
  formatMbit,
  formatRate,
  formatSeconds,
  hasFigures,
  liveFigures,
  liveTransferText,
} from "./liveFigures";

export { liveTransferText } from "./liveFigures";

const IdleWarning = ({ seconds }: { seconds: number }) =>
  seconds >= IDLE_WARN_SECONDS ? (
    <Text fontSize="sm" color="orange.fg" mt={2}>
      Nothing has reached the storage for {formatSeconds(seconds)}. The upload
      may be stuck.
    </Text>
  ) : null;

const Figure = ({
  label,
  value,
  sub,
}: {
  label: string;
  value: string;
  sub?: string;
}) => (
  <Box>
    <Text fontWeight="bold">{label}</Text>
    <Text color="fg.muted">
      {value}
      {sub && (
        <Text as="span" fontSize="xs">
          {" "}
          · {sub}
        </Text>
      )}
    </Text>
  </Box>
);

/** Detail view of a running backup (operation details). */
export const LiveTransferDetails = ({
  status,
}: {
  status: BackupProgressStatusEntry;
}) => {
  const f = liveFigures(status);
  if (!hasFigures(f)) return null;
  return (
    <Box mt={4} data-testid="live-transfer">
      <SimpleGrid columns={2} gap={4}>
        {f.uploadKnown && (
          <Figure
            label="Upload speed"
            value={formatRate(f.sentRate)}
            sub={formatMbit(f.sentRate)}
          />
        )}
        {f.uploadKnown && (
          <Figure label="Sent to storage" value={formatBytes(f.sent)} />
        )}
        <Figure label="Read speed" value={formatRate(f.readRate)} />
        <Figure
          label="Time"
          value={`${formatSeconds(f.elapsed)} elapsed`}
          sub={
            f.remaining > 0
              ? `about ${formatSeconds(f.remaining)} left`
              : undefined
          }
        />
      </SimpleGrid>
      <IdleWarning seconds={f.idleSeconds} />
    </Box>
  );
};

/** Compact line for the plan cards; orange while nothing is being sent. */
export const LiveTransferLine = ({
  status,
}: {
  status?: BackupProgressStatusEntry;
}) => {
  if (!status) return null;
  const text = liveTransferText(status);
  if (!text) return null;
  const idle = liveFigures(status).idleSeconds >= IDLE_WARN_SECONDS;
  return (
    <Text
      fontSize="12.5px"
      mt={1}
      color={idle ? "orange.fg" : "fg.muted"}
      data-testid="live-transfer-line"
    >
      {text}
    </Text>
  );
};
