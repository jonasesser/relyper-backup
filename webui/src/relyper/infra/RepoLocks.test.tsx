// relyper #101: tests for the repository lock panel.
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { RepoLocksPanel } from "./RepoLocks";

const lock = {
  created: "2026-12-02T00:14:24Z",
  age_minutes: 21,
  exclusive: false,
  host: "ac5a3ef27bac",
  pid: 1988,
  owner: "earlier_container",
  stale: true,
};

describe("RepoLocksPanel", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("shows the owner and removes after confirmation", async () => {
    const calls: { url: string; body?: string }[] = [];
    let removed = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        calls.push({ url: String(url), body: init?.body as string });
        if (String(url).includes("locks/remove")) {
          removed = true;
          return new Response(
            JSON.stringify({
              repo: "ftp",
              removed: [lock],
              message: "Removed 1 lock(s).",
            }),
          );
        }
        return new Response(
          JSON.stringify(
            removed
              ? {
                  repo: "ftp",
                  locks: [],
                  can_remove: false,
                  reason: "The repository has no locks.",
                }
              : { repo: "ftp", locks: [lock], token: "t1", can_remove: true },
          ),
        );
      }),
    );
    renderWithProviders(<RepoLocksPanel repo="ftp" />);
    fireEvent.click(screen.getByTestId("repo-locks-check-ftp"));
    expect(await screen.findByText(/Earlier container/)).toBeTruthy();
    expect(screen.getByText(/Host ac5a3ef27bac · process 1988/)).toBeTruthy();
    fireEvent.click(screen.getByTestId("repo-locks-ask-ftp"));
    fireEvent.click(screen.getByTestId("repo-locks-remove-ftp"));
    await waitFor(() => expect(screen.getByText(/has no locks/)).toBeTruthy());
    const post = calls.find((c) => c.url.includes("locks/remove"));
    expect(JSON.parse(post!.body!)).toEqual({ repo: "ftp", token: "t1" });
  });

  it("offers no removal while Relyper Backup works in the repository", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              repo: "ftp",
              locks: [{ ...lock, owner: "this_container", stale: false }],
              token: "t2",
              can_remove: false,
              reason:
                "Relyper Backup itself is working in this repository right now (process 1988).",
            }),
          ),
      ),
    );
    renderWithProviders(<RepoLocksPanel repo="ftp" />);
    fireEvent.click(screen.getByTestId("repo-locks-check-ftp"));
    expect(await screen.findByText(/working in this repository/)).toBeTruthy();
    expect(screen.queryByTestId("repo-locks-ask-ftp")).toBeNull();
  });
});
