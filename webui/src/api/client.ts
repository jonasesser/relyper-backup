import { useMemo } from "react";
import { createConnectTransport } from "@connectrpc/connect-web";
import { createClient } from "@connectrpc/connect";
import { Authentication } from "../../gen/ts/v1/authentication_pb";
import { Backrest } from "../../gen/ts/v1/service_pb";
import { BackrestSyncStateService } from "../../gen/ts/v1sync/syncservice_pb";
import { backendUrl } from "../state/buildcfg";
import { noteApiResponse } from "../relyper/app/session"; // relyper

const tokenKey = "backrest-ui-authToken";

export const setAuthToken = (token: string) => {
  localStorage.setItem(tokenKey, token);
};

const fetch = async (
  input: RequestInfo | URL,
  init?: RequestInit,
): Promise<Response> => {
  const headers = new Headers(init?.headers);
  let token = localStorage.getItem(tokenKey);
  if (token && token !== "") {
    headers.set("Authorization", "Bearer " + token);
  }
  init = { ...init, headers };
  // relyper: a 401 means the sign-in expired; open the sign-in dialog (#129).
  const resp = await window.fetch(input, init);
  noteApiResponse(
    typeof input === "string"
      ? input
      : input instanceof URL
        ? input.href
        : input.url,
    resp.status,
    !!token,
  );
  return resp;
};

export const transport = createConnectTransport({ // relyper: exported for src/relyper/api.ts
  baseUrl: backendUrl,
  useBinaryFormat: true,
  fetch: fetch as typeof globalThis.fetch,
});

export const authenticationService = createClient(Authentication, transport);

export const backrestService = createClient(Backrest, transport);

export const syncStateService = createClient(
  BackrestSyncStateService,
  transport,
);
