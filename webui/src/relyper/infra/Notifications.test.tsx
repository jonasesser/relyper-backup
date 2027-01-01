// Relyper-owned: tests for the notification card.
import { fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { Notifications } from "./Notifications";

const stub = (status: object, results?: object[]) =>
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async (url: string) =>
        new Response(
          JSON.stringify(
            String(url).endsWith("notify-test") ? { results } : status,
          ),
        ),
    ),
  );

describe("Notifications", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("sends a test and shows the mail server's answer", async () => {
    stub(
      {
        emails: ["ops@example.com"],
        mail_server: "mail.example.com:587",
        other_targets: 0,
        success_too: false,
      },
      [
        {
          target: "e-mail to ops@example.com",
          ok: false,
          error: "authentication failed: 535 bad login",
        },
      ],
    );
    renderWithProviders(<Notifications />);
    expect(await screen.findByText("E-mail on")).toBeTruthy();
    fireEvent.click(screen.getByTestId("notifications-test"));
    expect(await screen.findByText(/535 bad login/)).toBeTruthy();
    expect(screen.getByText("Failed")).toBeTruthy();
  });

  it("says what is missing", async () => {
    stub({ emails: [], other_targets: 0, success_too: false });
    renderWithProviders(<Notifications />);
    expect(await screen.findByText(/set RELYPER_NOTIFY_EMAIL/)).toBeTruthy();
    expect(screen.getByTestId("notifications-test")).toBeDisabled();
  });
});
