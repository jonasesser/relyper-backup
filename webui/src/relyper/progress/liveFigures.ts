// relyper: live transfer figures of a running backup as plain values and
// text (no React), shared by the views in this folder, the activity bar and
// the operation list subtitles.
import { BackupProgressStatusEntry } from "../../../gen/ts/v1/restic_pb";
import { formatBytes, formatDuration } from "../../lib/formatting";

/** Nothing sent for this long is shown as a warning. */
export const IDLE_WARN_SECONDS = 60;

export const formatRate = (bytesPerSecond: number) =>
  bytesPerSecond > 0 ? `${formatBytes(Math.round(bytesPerSecond))}/s` : "0 B/s";

export const formatMbit = (bytesPerSecond: number) =>
  `${((bytesPerSecond * 8) / 1_000_000).toFixed(1)} Mbit/s`;

export const formatSeconds = (s: number | bigint) =>
  formatDuration(Number(s) * 1000, { minUnit: "s" });

export interface LiveFigures {
  uploadKnown: boolean;
  sent: number;
  sentRate: number;
  idleSeconds: number;
  readRate: number;
  elapsed: number;
  remaining: number;
}

export const liveFigures = (st: BackupProgressStatusEntry): LiveFigures => ({
  uploadKnown: st.bytesSent !== undefined,
  sent: Number(st.bytesSent ?? 0),
  sentRate: st.bytesSentRate,
  idleSeconds: Number(st.sentIdleSeconds),
  readRate: st.bytesDoneRate,
  elapsed: Number(st.secondsElapsed),
  remaining: Number(st.secondsRemaining),
});

// True once the server sends any of the Relyper figures (older servers and
// old operations from before this feature have none).
export const hasFigures = (f: LiveFigures) =>
  f.uploadKnown || f.elapsed > 0 || f.readRate > 0;

/** One compact line for cards: "↑ 1.2 MiB/s · 340 MiB sent · ~5m left". */
export const liveTransferText = (status: BackupProgressStatusEntry) => {
  const f = liveFigures(status);
  if (!hasFigures(f)) return "";
  const parts: string[] = [];
  if (f.uploadKnown) {
    parts.push(`↑ ${formatRate(f.sentRate)}`);
    parts.push(`${formatBytes(f.sent)} sent`);
  } else {
    parts.push(`read ${formatRate(f.readRate)}`);
  }
  if (f.remaining > 0) parts.push(`~${formatSeconds(f.remaining)} left`);
  if (f.idleSeconds >= IDLE_WARN_SECONDS) {
    parts.push(`nothing sent for ${formatSeconds(f.idleSeconds)}`);
  }
  return parts.join(" · ");
};
