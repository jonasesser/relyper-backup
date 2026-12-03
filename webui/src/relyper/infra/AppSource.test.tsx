// relyper #106: tests for the app source view.
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithProviders } from "../../test/render";
import { AppSourceView, repoLabel, webURL } from "./AppSource";

describe("AppSource", () => {
  it("turns remotes into web links only for http(s) and scp addresses", () => {
    expect(webURL("https://github.com/acme/shop.git")).toBe(
      "https://github.com/acme/shop",
    );
    expect(webURL("git@github.com:acme/shop.git")).toBe(
      "https://github.com/acme/shop",
    );
    expect(webURL("javascript:alert(1)")).toBe("");
    expect(webURL("file:///srv/repo")).toBe("");
    expect(repoLabel("https://github.com/acme/shop.git")).toBe(
      "github.com/acme/shop",
    );
  });

  it("shows repository, branch and commit of a Git app", () => {
    renderWithProviders(
      <AppSourceView
        source={{
          origin: "git",
          git: [
            {
              service: "budget",
              path: "/etc/easypanel/projects/hosting/budget/code",
              url: "https://github.com/acme/budget.git",
              branch: "main",
              commit: "0123456789abcdef0123456789abcdef01234567",
              subject: "Fix totals",
              commit_time: "2026-11-30T10:00:00+01:00",
            },
          ],
          images: [
            {
              service: "budget",
              image: "easypanel/hosting/budget:latest",
              name: "easypanel/hosting/budget",
              tag: "latest",
              built: true,
              created: "2026-12-01T08:00:00Z",
            },
          ],
        }}
      />,
    );
    const repo = screen.getByText("github.com/acme/budget");
    expect(repo.closest("a")?.getAttribute("href")).toBe(
      "https://github.com/acme/budget",
    );
    expect(screen.getByText("main")).toBeTruthy();
    expect(screen.getByText("0123456").closest("a")?.getAttribute("href")).toBe(
      "https://github.com/acme/budget/commit/0123456789abcdef0123456789abcdef01234567",
    );
    expect(screen.getByText("Fix totals")).toBeTruthy();
    expect(screen.getByText("Built here")).toBeTruthy();
  });

  it("shows image, tag and digest of a registry image", () => {
    renderWithProviders(
      <AppSourceView
        source={{
          origin: "image",
          images: [
            {
              service: "db",
              image: "postgres:17",
              name: "postgres",
              tag: "17",
              digest:
                "postgres@sha256:4f3c2b1a0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b",
            },
          ],
        }}
      />,
    );
    expect(screen.getByText("postgres:17")).toBeTruthy();
    expect(screen.getByText("sha256:4f3c2b1a0e9d")).toBeTruthy();
    expect(screen.queryByTestId("source-git")).toBeNull();
  });
});
