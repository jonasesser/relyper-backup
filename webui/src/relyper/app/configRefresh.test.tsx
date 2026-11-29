// relyper: tests for the config refresh in AppProvider (webui/src/app/provider.tsx).
import React, { useEffect } from "react";
import { act, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { create } from "@bufbuild/protobuf";
import { ConfigSchema, PlanSchema } from "../../../gen/ts/v1/config_pb";
import { AppProvider, useConfig } from "../../app/provider";
import { backrestService } from "../../api/client";

const Plans = () => {
  const [config, setConfig] = useConfig();
  useEffect(() => {
    setConfig(create(ConfigSchema, { instance: "test" }));
  }, []);
  return (
    <div data-testid="plans">
      {config?.plans.map((p) => p.id).join(",") || "none"}
    </div>
  );
};

const fresh = create(ConfigSchema, {
  instance: "test",
  plans: [create(PlanSchema, { id: "db-database" })],
});

describe("AppProvider config refresh", () => {
  afterEach(() => vi.restoreAllMocks());

  it("reloads the config when a new #/ route is opened", async () => {
    const get = vi
      .spyOn(backrestService, "getConfig")
      .mockResolvedValue(fresh as any);
    render(
      <AppProvider>
        <Plans />
      </AppProvider>,
    );
    expect(await screen.findByText("none")).toBeInTheDocument();
    act(() => {
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await waitFor(() =>
      expect(screen.getByTestId("plans")).toHaveTextContent("db-database"),
    );
    expect(get).toHaveBeenCalledTimes(1);
  });

  it("reloads the config when the page becomes visible again", async () => {
    const get = vi
      .spyOn(backrestService, "getConfig")
      .mockResolvedValue(fresh as any);
    render(
      <AppProvider>
        <Plans />
      </AppProvider>,
    );
    await screen.findByText("none");
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await waitFor(() => expect(get).toHaveBeenCalled());
    await waitFor(() =>
      expect(screen.getByTestId("plans")).toHaveTextContent("db-database"),
    );
  });
});
