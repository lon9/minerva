import { Code, ConnectError } from "@connectrpc/connect";

const PERMISSION_DENIED_MESSAGE =
  "You don't have permission to perform this action. Contact your project owner if you believe this is a mistake.";

/**
 * Formats an error caught from a Connect RPC call for display in the UI.
 *
 * `permission_denied` is special-cased to a friendly message rather than the
 * raw server message: the UI does not gate which actions are shown (see
 * web-console-design.md 9章, YAGNI decision), so `CheckPermission` on the
 * server is the only place authorization is actually decided, and this is
 * simply where its rejection surfaces to the user.
 */
export function getErrorMessage(error: unknown, fallback: string): string {
  if (error instanceof ConnectError) {
    return error.code === Code.PermissionDenied ? PERMISSION_DENIED_MESSAGE : error.rawMessage;
  }
  if (error instanceof Error) {
    return error.message;
  }
  return fallback;
}

/** True when the server rejected the call for lack of permission (as opposed to a transient failure). */
export function isPermissionDenied(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.PermissionDenied;
}

const TRACE_ID_PATTERN = /\(trace_id=([0-9a-f]{32})\)/;

/**
 * The trace id the server appended to an internal error ("... (trace_id=...)"),
 * which finds the matching Control Plane log entry. Undefined when the error has none.
 */
export function getTraceId(error: unknown): string | undefined {
  if (!(error instanceof ConnectError)) return undefined;
  return TRACE_ID_PATTERN.exec(error.rawMessage)?.[1];
}
