// relyper #114: tests for the repository key check.
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { RepoKeyCheck } from "./RepoKeyCheck";

describe("RepoKeyCheck", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("shows that it was never checked, then the result of a check", async () => {
    const calls: { url: string; body?: string }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        calls.push({ url: String(url), body: init?.body as string });
        if (String(url).includes("repo-key/check")) {
          return new Response(
            JSON.stringify({
              repo: "ftp",
              at: "2026-12-06T01:00:00Z",
              ok: true,
              same_as_server: true,
              key_id: "1a2b3c4d",
              key_user: "root",
              keys: 2,
              message: "This password opens the repository.",
            }),
          );
        }
        return new Response(JSON.stringify({ repo: "ftp", last_check: null }));
      }),
    );
    renderWithProviders(<RepoKeyCheck repo="ftp" />);
    expect(await screen.findByText(/Not checked yet/)).toBeTruthy();
    fireEvent.click(screen.getByTestId("repo-key-open-ftp"));
    fireEvent.change(screen.getByTestId("repo-key-input-ftp"), {
      target: { value: "s3cret" },
    });
    fireEvent.click(screen.getByTestId("repo-key-check-ftp"));
    expect(await screen.findByText("Opens the repository")).toBeTruthy();
    expect(screen.getByText("Same key as Relyper Backup")).toBeTruthy();
    expect(screen.getByText(/key 1a2b3c4d · user root/)).toBeTruthy();
    const post = calls.find((c) => c.url.includes("repo-key/check"));
    expect(JSON.parse(post!.body!)).toEqual({
      repo: "ftp",
      password: "s3cret",
    });
    // The input is gone and holds no password any more.
    expect(screen.queryByTestId("repo-key-input-ftp")).toBeNull();
  });

  it("shows a wrong password from the last check", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              repo: "ftp",
              last_check: {
                repo: "ftp",
                at: "2026-12-05T10:00:00Z",
                ok: false,
                message: "This password does not open the repository.",
              },
            }),
          ),
      ),
    );
    renderWithProviders(<RepoKeyCheck repo="ftp" />);
    await waitFor(() =>
      expect(screen.getByText("Does not open the repository")).toBeTruthy(),
    );
    expect(screen.getByText(/Last checked/)).toBeTruthy();
  });
});
