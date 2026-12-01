// relyper: tests for the list of all restore tests (#99).
import { fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { RestoreTestOverview } from "./RestoreTestOverview";

const json = (body: unknown) =>
  new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });

const overview = {
  interval_days: 7,
  retest_hours: 20,
  tests: [
    {
      kind: "database",
      target: "easypanel:mongo",
      name: "mongo",
      apps: [{ id: "easypanel:mongo", name: "mongo" }],
      running: false,
      last: {
        time: "2026-12-01T22:55:24Z",
        ok: false,
        error: "restic: Load(<data/48ca48e91d>) failed",
        summary: "",
        trigger: "schedule",
      },
      history: [],
      next: { at: "2099-01-01T00:00:00Z" },
    },
    {
      kind: "database",
      target: "easypanel:shop-db",
      name: "shop-db",
      apps: [{ id: "easypanel:shop-db", name: "shop-db" }],
      running: false,
      last: {
        time: "2026-12-01T23:21:06Z",
        ok: true,
        warnings: ["reading the dump failed 1 time and worked on try 2"],
        summary: "1 of 1 databases restored and checked",
        trigger: "manual",
      },
      history: [
        {
          time: "2026-12-01T22:46:44Z",
          ok: false,
          summary: "",
          error: "x",
          trigger: "schedule",
        },
      ],
      next: { at: "2099-01-01T00:00:00Z", after_backup: true },
    },
    {
      kind: "files",
      target: "others",
      name: "others",
      apps: [
        { id: "easypanel:a", name: "a" },
        { id: "easypanel:b", name: "b" },
      ],
      running: false,
      last: {
        time: "2026-12-01T20:00:00Z",
        ok: true,
        summary: "5 of 5 sample files restored with the expected size",
        trigger: "schedule",
      },
      history: [],
    },
  ],
};

describe("RestoreTestOverview", () => {
  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        Promise.resolve(
          json(
            url.includes("restore-tests")
              ? overview
              : { database_restore_tests: null, file_restore_tests: null },
          ),
        ),
      ),
    );
  });
  afterEach(() => vi.unstubAllGlobals());

  it("lists all tests with status, warnings, history and the next run", async () => {
    renderWithProviders(<RestoreTestOverview />);
    const mongo = await screen.findByTestId(
      "overview-database-easypanel:mongo",
    );
    expect(mongo).toHaveTextContent("Failed");
    expect(mongo).toHaveTextContent("data/48ca48e91d");
    const shop = screen.getByTestId("overview-database-easypanel:shop-db");
    expect(shop).toHaveTextContent("OK after retry");
    expect(shop).toHaveTextContent("after the next backup");
    expect(within(shop).getByTestId("test-history")).toBeInTheDocument();
    expect(screen.getByTestId("overview-files-others")).toHaveTextContent(
      "Apps in this plan:",
    );
    expect(screen.getByTestId("restore-test-overview")).toHaveTextContent(
      "every 7 days",
    );
  });

  it("filters and opens an app", async () => {
    const open = vi.fn();
    renderWithProviders(<RestoreTestOverview onOpenApp={open} />);
    await screen.findByTestId("overview-files-others");
    fireEvent.click(screen.getByTestId("overview-filter-attention"));
    expect(screen.queryByTestId("overview-files-others")).toBeNull();
    expect(
      screen.getByTestId("overview-database-easypanel:shop-db"),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("overview-filter-all"));
    const files = screen.getByTestId("overview-files-others");
    fireEvent.click(within(files).getAllByTestId("overview-app")[1]);
    expect(open).toHaveBeenCalledWith("easypanel:b", "b");
    fireEvent.click(within(files).getByTestId("overview-open"));
    expect(await within(files).findByTestId("file-test")).toBeInTheDocument();
  });
});
