// relyper: tests for the restore test panel (#93).
import { fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { RestoreTests } from "./RestoreTests";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const older = "2026-11-30T02:00:00Z";
const now = "2026-12-01T22:10:00Z";

const dbRecord = {
  app: "compose:shop",
  plan: "app-shop",
  snapshot_id: "abcdef1234",
  snapshot_time: older,
  time: "2026-12-01T21:00:00Z",
  ok: true,
  trigger: "manual",
  results: [
    {
      service: "db",
      database: "shop",
      engine: "postgres",
      ok: true,
      expected: { shop: 2, postgres: 0 },
      restored: { shop: 2, postgres: 0 },
      duration: "4.2s",
    },
  ],
  steps: [
    {
      time: "2026-12-01T21:00:00Z",
      text: "Finding the newest snapshot",
      detail: "snapshot abcdef12",
      state: "ok",
    },
    {
      time: "2026-12-01T21:00:05Z",
      text: "Deleting the temporary folder",
      state: "ok",
    },
  ],
};

describe("RestoreTests", () => {
  let results: Record<string, unknown>;
  let fetchMock: ReturnType<typeof vi.fn>;
  beforeEach(() => {
    results = { database_restore_tests: null, file_restore_tests: null };
    fetchMock = vi.fn((url: string) => {
      if (url.includes("results")) return Promise.resolve(json(results));
      if (url.includes("verify"))
        return Promise.resolve(
          json(
            {
              error: "a database restore test of this app is already running",
            },
            409,
          ),
        );
      return Promise.resolve(json({ message: "started" }, 202));
    });
    vi.stubGlobal("fetch", fetchMock);
  });
  afterEach(() => vi.unstubAllGlobals());

  it("explains that live data is not touched", async () => {
    renderWithProviders(
      <RestoreTests app="compose:shop" database plans={["app-shop"]} />,
    );
    expect(await screen.findByTestId("restore-tests-info")).toHaveTextContent(
      "never touches your running apps",
    );
    expect(screen.getByTestId("db-test")).toHaveTextContent("not run yet");
    expect(screen.getByTestId("file-test")).toHaveTextContent("not run yet");
  });

  it("shows a running test with its steps", async () => {
    results = {
      database_restore_tests: [dbRecord],
      file_restore_tests: null,
      live_database_test: {
        kind: "database",
        target: "compose:shop",
        trigger: "manual",
        started: now,
        running: true,
        ok: false,
        steps: [
          { time: now, text: "Finding the newest snapshot", state: "ok" },
          {
            time: now,
            text: "db/shop: restoring the dump into the throwaway database",
            state: "running",
          },
        ],
      },
    };
    renderWithProviders(<RestoreTests app="compose:shop" database />);
    const block = await screen.findByTestId("db-test");
    expect(await within(block).findByTestId("test-running")).toBeVisible();
    expect(block).toHaveTextContent(
      "Now: db/shop: restoring the dump into the throwaway database…",
    );
    expect(block).toHaveTextContent("Previous result: OK");
    expect(within(block).getByTestId("test-steps")).toHaveTextContent(
      "Finding the newest snapshot",
    );
    expect(within(block).getByTestId("db-test-run")).toBeDisabled();
  });

  it("shows a test that failed before a result was stored", async () => {
    results = {
      database_restore_tests: [dbRecord],
      file_restore_tests: null,
      live_database_test: {
        kind: "database",
        target: "compose:shop",
        trigger: "manual",
        started: now,
        finished: now,
        running: false,
        ok: false,
        error: "no snapshot with database dumps of compose:shop yet",
        steps: [
          {
            time: now,
            text: "Finding the newest snapshot",
            detail: "no snapshot with database dumps of compose:shop yet",
            state: "failed",
          },
        ],
      },
    };
    renderWithProviders(<RestoreTests app="compose:shop" database />);
    expect(await screen.findByTestId("test-error")).toHaveTextContent(
      "no snapshot with database dumps",
    );
    // Steps of a failed test are open without a click.
    expect(screen.getByTestId("test-steps")).toBeVisible();
  });

  it("shows the result per database and its tables", async () => {
    results = { database_restore_tests: [dbRecord], file_restore_tests: null };
    renderWithProviders(<RestoreTests app="compose:shop" database />);
    const block = await screen.findByTestId("db-test");
    expect(
      await within(block).findByText(/1 of 1 database restored and matching/),
    ).toBeVisible();
    fireEvent.click(within(block).getByTestId("db-test-details"));
    expect(within(block).getByTestId("db-result")).toHaveTextContent(
      "db / shop",
    );
    expect(within(block).getAllByTestId("db-count")[1]).toHaveTextContent(
      "shop2 tables → 2 tables",
    );
  });

  it("shows why a test could not start", async () => {
    renderWithProviders(<RestoreTests app="compose:shop" database />);
    fireEvent.click(await screen.findByTestId("db-test-run"));
    expect(
      await screen.findByText(/already running/, undefined, { timeout: 3000 }),
    ).toBeInTheDocument();
  });

  it("lists the sample files of a file restore test", async () => {
    results = {
      database_restore_tests: null,
      file_restore_tests: [
        {
          plan: "app-shop",
          snapshot_id: "1234567890",
          time: "2026-12-01T21:00:00Z",
          ok: false,
          trigger: "schedule",
          files: [
            { path: "/srv/shop/a.txt", size: 1200, ok: true },
            {
              path: "/srv/shop/b.bin",
              size: 99,
              ok: false,
              error: "restored size 98, expected 99",
            },
          ],
        },
      ],
    };
    renderWithProviders(
      <RestoreTests app="compose:shop" plans={["app-shop"]} />,
    );
    const block = await screen.findByTestId("file-test");
    expect(
      await within(block).findByText(/1 of 2 sample files restored/),
    ).toBeVisible();
    expect(within(block).getByTestId("file-results")).toHaveTextContent(
      "restored size 98, expected 99",
    );
    expect(block).toHaveTextContent("automatic");
  });
});

describe("RestoreTests with several plans", () => {
  afterEach(() => vi.unstubAllGlobals());
  it("offers a file restore test for every plan of the app", async () => {
    const calls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) => {
        calls.push(url);
        return Promise.resolve(
          json({ database_restore_tests: null, file_restore_tests: null }),
        );
      }),
    );
    renderWithProviders(
      <RestoreTests
        app="compose:shop"
        database
        plans={["others", "app-system-easypanel"]}
      />,
    );
    expect(await screen.findByTestId("file-test")).toHaveTextContent(
      "plan others",
    );
    expect(
      screen.getByTestId("file-test-app-system-easypanel"),
    ).toHaveTextContent("plan app-system-easypanel");
    fireEvent.click(screen.getByTestId("file-test-app-system-easypanel-run"));
    await vi.waitFor(() =>
      expect(calls.some((c) => c.includes("restore-test"))).toBe(true),
    );
  });

  it("shows a pass after a retry as a warning and the next automatic test", async () => {
    const results = {
      database_restore_tests: [
        {
          ...dbRecord,
          warnings: [
            "db: reading the dump from the storage failed 1 time and worked on try 2",
          ],
        },
      ],
      file_restore_tests: null,
      next_database_test: { at: "2099-01-01T00:00:00Z", after_backup: true },
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.resolve(json(results))),
    );
    renderWithProviders(<RestoreTests app="compose:shop" database />);
    const card = await screen.findByTestId("db-test");
    expect(await within(card).findByTestId("test-warning")).toHaveTextContent(
      "OK after retry",
    );
    expect(within(card).getByTestId("test-warnings")).toHaveTextContent(
      "worked on try 2",
    );
    expect(within(card).getByTestId("test-next")).toHaveTextContent(
      "after the next backup",
    );
  });
});
