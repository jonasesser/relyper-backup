// relyper: tests for the live transfer figures of a running backup.
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { create } from "@bufbuild/protobuf";
import { BackupProgressStatusEntrySchema } from "../../../gen/ts/v1/restic_pb";
import { renderWithProviders } from "../../test/render";
import {
  LiveTransferDetails,
  LiveTransferLine,
  liveTransferText,
} from "./LiveTransfer";

const running = (extra: Record<string, unknown>) =>
  create(BackupProgressStatusEntrySchema, {
    percentDone: 0.2,
    totalBytes: 1000n,
    bytesDone: 200n,
    secondsElapsed: 125n,
    ...extra,
  });

describe("LiveTransfer", () => {
  it("shows upload speed, sent bytes and time left", () => {
    const st = running({
      bytesSent: 3n * 1024n * 1024n,
      bytesSentRate: 2 * 1024 * 1024,
      bytesDoneRate: 1024,
      secondsRemaining: 90n,
    });
    renderWithProviders(<LiveTransferDetails status={st} />);
    expect(screen.getByText("Upload speed")).toBeTruthy();
    expect(screen.getByText(/2 MiB\/s/)).toBeTruthy();
    expect(screen.getByText("3 MiB")).toBeTruthy();
    expect(screen.getByText(/2m5s elapsed/)).toBeTruthy();
    expect(screen.getByText(/about 1m30s left/)).toBeTruthy();
    expect(screen.queryByText(/may be stuck/)).toBeNull();
    expect(liveTransferText(st)).toBe("↑ 2 MiB/s · 3 MiB sent · ~1m30s left");
  });

  it("warns when nothing was sent for a while", () => {
    const st = running({ bytesSent: 10n, sentIdleSeconds: 300n });
    renderWithProviders(<LiveTransferLine status={st} />);
    expect(
      screen.getByText("↑ 0 B/s · 10 B sent · nothing sent for 5m"),
    ).toBeTruthy();
  });

  it("does not invent an upload figure the server could not measure", () => {
    const st = running({ bytesDoneRate: 2048 });
    renderWithProviders(<LiveTransferDetails status={st} />);
    expect(screen.queryByText("Upload speed")).toBeNull();
    expect(screen.getByText("Read speed")).toBeTruthy();
    expect(liveTransferText(st)).toBe("read 2 KiB/s");
  });

  it("shows nothing for operations without the figures", () => {
    const st = create(BackupProgressStatusEntrySchema, { bytesDone: 5n });
    const { container } = renderWithProviders(
      <LiveTransferDetails status={st} />,
    );
    expect(container.querySelector("[data-testid=live-transfer]")).toBeNull();
    expect(liveTransferText(st)).toBe("");
  });
});
