// relyper: tests for the expired sign-in and old build handling (#129).
import React from "react";
import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { create } from "@bufbuild/protobuf";
import { ConfigSchema } from "../../../gen/ts/v1/config_pb";
import { renderWithProviders } from "../../test/render";
import {
  CHUNK_RELOAD_KEY,
  SESSION_EXPIRED_EVENT,
  handleChunkLoadError,
  isTokenExpired,
  noteApiResponse,
  tokenExpiresAt,
} from "./session";
import { SessionWatch } from "./SessionWatch";

const b64url = (o: object) =>
  btoa(JSON.stringify(o))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");
const jwt = (payload: object) =>
  `${b64url({ alg: "HS256" })}.${b64url(payload)}.sig`;

describe("token expiry", () => {
  it("reads exp from a JWT", () => {
    expect(tokenExpiresAt(jwt({ exp: 1000 }))).toBe(1_000_000);
    expect(tokenExpiresAt(jwt({ sub: "x" }))).toBeNull();
    expect(tokenExpiresAt("not-a-jwt")).toBeNull();
    expect(tokenExpiresAt("a.%%%.c")).toBeNull();
    expect(tokenExpiresAt(null)).toBeNull();
  });

  it("treats a token without exp as valid", () => {
    expect(isTokenExpired(jwt({ exp: 1000 }), 1_000_000)).toBe(true);
    expect(isTokenExpired(jwt({ exp: 1000 }), 999_999)).toBe(false);
    expect(isTokenExpired(jwt({}), 5e12)).toBe(false);
    expect(isTokenExpired(null)).toBe(false);
  });
});

describe("noteApiResponse", () => {
  const listener = vi.fn();
  beforeEach(() => window.addEventListener(SESSION_EXPIRED_EVENT, listener));
  afterEach(() => {
    window.removeEventListener(SESSION_EXPIRED_EVENT, listener);
    listener.mockReset();
  });

  it("reports a 401 on a request that carried a token", () => {
    noteApiResponse("/v1.Backrest/GetConfig", 401, true);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("ignores other statuses, requests without token and the login call", () => {
    noteApiResponse("/v1.Backrest/GetConfig", 200, true);
    noteApiResponse("/v1.Backrest/GetConfig", 403, true);
    noteApiResponse("/v1.Backrest/GetConfig", 401, false);
    noteApiResponse("/v1.Authentication/Login", 401, true);
    expect(listener).not.toHaveBeenCalled();
  });
});

describe("handleChunkLoadError", () => {
  afterEach(() => sessionStorage.clear());

  it("reloads once and not again within a minute", () => {
    const reload = vi.fn();
    expect(handleChunkLoadError(reload, 100_000)).toBe(true);
    expect(sessionStorage.getItem(CHUNK_RELOAD_KEY)).toBe("100000");
    expect(handleChunkLoadError(reload, 130_000)).toBe(false);
    expect(handleChunkLoadError(reload, 161_000)).toBe(true);
    expect(reload).toHaveBeenCalledTimes(2);
  });
});

describe("SessionWatch", () => {
  beforeEach(() => {
    vi.spyOn(window, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ enabled: false }), { status: 200 }),
    );
  });
  afterEach(() => {
    vi.restoreAllMocks();
    localStorage.clear();
  });

  const config = create(ConfigSchema, { instance: "test" });

  it("opens the sign-in dialog when the server answers 401", async () => {
    renderWithProviders(<SessionWatch />, { config });
    expect(screen.queryByTestId("login-submit")).toBeNull();
    act(() => {
      window.dispatchEvent(new Event(SESSION_EXPIRED_EVENT));
    });
    expect(await screen.findByTestId("login-submit")).toBeInTheDocument();
  });

  it("opens the sign-in dialog when the stored token has expired", async () => {
    localStorage.setItem("backrest-ui-authToken", jwt({ exp: 1 }));
    renderWithProviders(<SessionWatch />, { config });
    expect(await screen.findByTestId("login-submit")).toBeInTheDocument();
  });

  it("leaves startup to AuthenticationBoundary until a config has loaded", async () => {
    localStorage.setItem("backrest-ui-authToken", jwt({ exp: 1 }));
    renderWithProviders(<SessionWatch />, { config: null });
    act(() => {
      window.dispatchEvent(new Event(SESSION_EXPIRED_EVENT));
    });
    await new Promise((r) => setTimeout(r, 50));
    await waitFor(() =>
      expect(screen.queryByTestId("login-submit")).toBeNull(),
    );
  });
});
