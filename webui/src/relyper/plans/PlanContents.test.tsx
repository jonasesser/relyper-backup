// relyper: tests of the "What this plan backs up" box.
import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { makePlan } from "../../test/proto";
import { infraApi } from "../infra/infraApi";
import { PlanContents } from "./PlanContents";

afterEach(() => vi.restoreAllMocks());

describe("PlanContents", () => {
  it("groups the plan's paths by app", async () => {
    vi.spyOn(infraApi, "planContents").mockResolvedValue({
      plan: "others",
      paths: [
        {
          path: "/var/lib/docker/volumes/hosting_rotki_data/_data",
          kind: "data",
          app: "rotki",
          service: "rotki",
          name: "hosting_rotki_data",
          container_path: "/data",
          class: "persistent",
        },
        { path: "/srv/x", kind: "other" },
      ],
      databases: [{ app: "rotki", service: "rotki", database: "*" }],
      excludes: ["node_modules"],
    });
    const { user } = renderWithProviders(
      <PlanContents plan={makePlan({ id: "others" })} />,
    );
    expect(await screen.findByText("rotki")).toBeInTheDocument();
    expect(
      screen.getByText(/1 app · 1 volume · 1 database server · 1 path/),
    ).toBeInTheDocument();
    await user.click(screen.getByTestId("plan-contents-toggle"));
    expect(
      screen.getByText("rotki · hosting_rotki_data → /data"),
    ).toBeInTheDocument();
    expect(screen.getByText("rotki · all databases")).toBeInTheDocument();
    expect(screen.getByText("node_modules")).toBeInTheDocument();
  });

  it("shows the configured paths when the API is not available", async () => {
    vi.spyOn(infraApi, "planContents").mockRejectedValue(new Error("404"));
    renderWithProviders(
      <PlanContents
        plan={makePlan({ id: "p", paths: ["/srv/a", "/srv/b"] })}
      />,
    );
    expect(await screen.findByText("/srv/a, /srv/b")).toBeInTheDocument();
  });
});
