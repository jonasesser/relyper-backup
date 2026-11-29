// relyper: tests for the database list of "Databases only".
import React from "react";
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithProviders } from "../../test/render";
import { DatabaseSetup, initialSelection, toChoices } from "./DatabaseSetup";
import { DatabaseServer } from "./infraApi";

const servers: DatabaseServer[] = [
  {
    app: "easypanel:hosting_budget",
    app_name: "budget",
    service: "budget",
    engine: "sqlite",
    state: "running",
    bytes: 3 * 1024 * 1024,
    per_database: true,
    databases: [
      {
        name: "/var/lib/docker/volumes/v/_data/server-files/account.sqlite",
        label: "server-files/account.sqlite",
        objects: 4,
        bytes: 3 * 1024 * 1024,
        single: true,
      },
    ],
  },
  {
    app: "easypanel:hosting_database",
    app_name: "database",
    service: "database",
    engine: "mongodb",
    state: "running",
    bytes: -1,
    per_database: true,
    databases: [{ name: "shop", objects: 3, bytes: -1, single: true }],
  },
];

describe("DatabaseSetup", () => {
  it("lists SQLite databases like other databases", () => {
    const sel = initialSelection(servers);
    renderWithProviders(
      <DatabaseSetup
        servers={servers}
        sel={sel}
        setSel={() => {}}
        plans={["budget", "database"]}
        setPlans={() => {}}
        guardOutdated
      />,
    );
    const budget = screen.getByTestId("setup-server-budget-budget");
    expect(budget).toHaveTextContent("sqlite");
    expect(budget).toHaveTextContent(
      "server-files/account.sqlite3.0 MB · 4 tables",
    );
    expect(
      screen.getByTestId("setup-server-database-database"),
    ).toHaveTextContent("3 collections");
    expect(screen.getByTestId("guard-outdated")).toBeInTheDocument();
    // All databases of the volume chosen: the plan takes all of them.
    expect(toChoices(servers, sel)[0]).toMatchObject({
      plan: "budget",
      service: "budget",
      database: "*",
    });
  });
});
