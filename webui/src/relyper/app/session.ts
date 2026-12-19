// relyper: Relyper-owned. Keeps an open page usable when the sign-in expires
// or a new version was deployed (#129).
//
// A sign-in (Relyper Identity or a local user) is a token with a fixed
// lifetime. Once it has expired every API call answers 401, but an open page
// did not notice: the live stream retried quietly, lists showed "no
// operations" and buttons failed. Now any 401 and an expired token found on
// a timer or when the tab comes back open the sign-in dialog.
//
// After a deploy the hashed chunks of the old build are gone (404). An old
// tab that opens a page it had not loaded yet failed to import it and React
// dropped the whole UI. Vite reports that as "vite:preloadError"; the page is
// then loaded again, at most once a minute so a broken build cannot loop.

export const SESSION_EXPIRED_EVENT = "relyper:session-expired";

const TOKEN_KEY = "backrest-ui-authToken"; // same key as api/client.ts

/** Expiry of a JWT in ms since the epoch, or null if it has none or is not a JWT. */
export const tokenExpiresAt = (token: string | null): number | null => {
  if (!token) return null;
  const part = token.split(".")[1];
  if (!part) return null;
  try {
    const json = atob(part.replace(/-/g, "+").replace(/_/g, "/"));
    const exp = JSON.parse(json)?.exp;
    return typeof exp === "number" ? exp * 1000 : null;
  } catch {
    return null;
  }
};

export const isTokenExpired = (
  token: string | null,
  now: number = Date.now(),
): boolean => {
  const exp = tokenExpiresAt(token);
  return exp !== null && now >= exp;
};

export const storedTokenExpired = (now?: number): boolean =>
  isTokenExpired(localStorage.getItem(TOKEN_KEY), now);

/**
 * Called by the API client for every response. A 401 on a request that
 * carried a token means the sign-in is no longer valid. The login call
 * itself is left out: a wrong password must not reset the open dialog.
 */
export const noteApiResponse = (
  url: string,
  status: number,
  sentToken: boolean,
) => {
  if (status !== 401 || !sentToken) return;
  if (url.includes("/v1.Authentication/")) return;
  window.dispatchEvent(new Event(SESSION_EXPIRED_EVENT));
};

export const CHUNK_RELOAD_KEY = "relyper-chunk-reload";
const CHUNK_RELOAD_MIN_GAP_MS = 60_000;

/** Reloads the page once when a chunk of an old build cannot be loaded. */
export const handleChunkLoadError = (
  reload: () => void = () => window.location.reload(),
  now: number = Date.now(),
): boolean => {
  let last = 0;
  try {
    last = Number(sessionStorage.getItem(CHUNK_RELOAD_KEY) || 0);
  } catch {
    // Storage blocked: still reload, the browser's own limits apply.
  }
  if (now - last < CHUNK_RELOAD_MIN_GAP_MS) return false;
  try {
    sessionStorage.setItem(CHUNK_RELOAD_KEY, String(now));
  } catch {
    // ignore
  }
  reload();
  return true;
};

export const installChunkReload = () => {
  window.addEventListener("vite:preloadError", () => {
    handleChunkLoadError();
  });
};
