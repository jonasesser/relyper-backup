// Relyper-owned helpers for requests from the web UI.
import { ConnectError } from "@connectrpc/connect";

/**
 * isConnectionLost reports whether a request failed because the connection
 * to the server was lost (the browser's fetch failed), not because the
 * server returned an error. Mobile Safari reports this as "Load failed" when
 * a long request is cut off, e.g. while the phone is locked.
 */
export function isConnectionLost(e: unknown): boolean {
  const cause = e instanceof ConnectError ? e.cause : e;
  return cause instanceof TypeError;
}
