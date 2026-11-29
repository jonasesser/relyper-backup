import { describe, expect, it } from "vitest";
import { Code, ConnectError } from "@connectrpc/connect";
import { isConnectionLost } from "./network";

describe("isConnectionLost", () => {
  it("is true for a failed fetch", () => {
    expect(
      isConnectionLost(ConnectError.from(new TypeError("Load failed"))),
    ).toBe(true);
    expect(isConnectionLost(new TypeError("Failed to fetch"))).toBe(true);
  });
  it("is false for a server error", () => {
    expect(
      isConnectionLost(new ConnectError("restic failed", Code.Unknown)),
    ).toBe(false);
    expect(isConnectionLost(new Error("x"))).toBe(false);
  });
});
