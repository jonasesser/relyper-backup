// relyper: tests for the storage use view.
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { StorageUsage, bytes } from "./StorageUsage";

describe("StorageUsage", () => {
  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify([
              {
                repo: "hosteurope",
                location: "rclone:hosteurope:relyper",
                stored_bytes: 5 * 1024 ** 3,
                uncompressed_bytes: 8 * 1024 ** 3,
                snapshots: 40,
                stats_at: "2026-11-28T10:00:00Z",
                used_bytes: 5 * 1024 ** 3,
                plans: [
                  {
                    plan: "app-budget",
                    apps: ["budget"],
                    snapshots: 7,
                    latest_size_bytes: 300 * 1024 ** 2,
                    latest_added_bytes: 2 * 1024 ** 2,
                    added_bytes: 320 * 1024 ** 2,
                  },
                  {
                    plan: "app-easypanel",
                    apps: ["Easypanel"],
                    snapshots: 7,
                    latest_size_bytes: 12 * 1024 ** 2,
                    latest_added_bytes: 40 * 1024,
                    added_bytes: 13 * 1024 ** 2,
                  },
                ],
                pinned: [
                  {
                    id: "abcdef0123456789",
                    plan: "app-budget",
                    time: "2026-11-01T02:30:00Z",
                    size_bytes: 300 * 1024 ** 2,
                  },
                ],
              },
              {
                repo: "local",
                location: "/backups",
                stored_bytes: 0,
                snapshots: 0,
                used_bytes: 9 * 1024 ** 3,
                used_estimated: true,
                limit: { bytes: 10 * 1024 ** 3, block: true },
                limit_state: "warning",
                plans: [],
              },
            ]),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
      ),
    );
  });
  afterEach(() => vi.unstubAllGlobals());

  it("shows the repository size and what each plan stores", async () => {
    renderWithProviders(<StorageUsage />);
    const repo = await screen.findByTestId("usage-repo-hosteurope");
    expect(repo).toHaveTextContent("5.0 GB on the storage");
    const ep = screen.getByTestId("usage-plan-app-easypanel");
    expect(ep).toHaveTextContent("Easypanel");
    expect(ep).toHaveTextContent("12.0 MB");
    expect(ep).toHaveTextContent("+40.0 KB new");
    const pinned = screen.getByTestId("usage-pinned-hosteurope");
    expect(pinned).toHaveTextContent("Pinned snapshots (1)");
    expect(pinned).toHaveTextContent("abcdef01");
    expect(pinned).toHaveTextContent("Unpin");
  });

  it("adds up all repositories and shows the limit", async () => {
    renderWithProviders(<StorageUsage />);
    const total = await screen.findByTestId("usage-total");
    expect(total).toHaveTextContent("about 14.0 GB on the storage");
    expect(total).toHaveTextContent(
      "2 repositories · 14 snapshots · 1 with limit",
    );
    expect(total).toHaveTextContent("1 not measured");
    expect(total).toHaveTextContent("local: over 80 %");
    const limit = screen.getByTestId("usage-limit-local");
    expect(limit).toHaveTextContent("about 9.0 GB of 10.0 GB limit (90 %)");
    expect(limit).toHaveTextContent("New backups are refused at the limit.");
    expect(screen.queryByTestId("usage-limit-hosteurope")).toBeNull();
  });

  it("sets a limit", async () => {
    renderWithProviders(<StorageUsage />);
    fireEvent.click(await screen.findByTestId("usage-limit-open-hosteurope"));
    fireEvent.change(screen.getByTestId("usage-limit-value-hosteurope"), {
      target: { value: "20" },
    });
    fireEvent.click(screen.getByTestId("usage-limit-save-hosteurope"));
    await waitFor(() => {
      const post = (fetch as any).mock.calls.find((c: any[]) =>
        String(c[0]).includes("limit/set"),
      );
      expect(post).toBeTruthy();
      expect(JSON.parse(post[1].body)).toEqual({
        repo: "hosteurope",
        limit_bytes: 20 * 1024 ** 3,
        block: true,
      });
    });
  });

  it("formats sizes", () => {
    expect(bytes(0)).toBe("0 B");
    expect(bytes(1536)).toBe("1.5 KB");
    expect(bytes(300 * 1024 ** 2)).toBe("300 MB");
  });
});
