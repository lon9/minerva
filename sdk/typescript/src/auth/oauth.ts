import { Code, ConnectError } from "@connectrpc/connect";

export type FetchFn = typeof fetch;

export const OAUTH_HTTP_TIMEOUT_MS = 10_000;
const MAX_BODY_BYTES = 1 << 20;

/** Token endpoint response (RFC 6749 section 5.1), already validated. */
export interface OAuthToken {
  accessToken: string;
  refreshToken?: string;
  /** Epoch milliseconds, or undefined when the server gave no expires_in. */
  expiresAtMs?: number;
}

/**
 * POSTs a form to an OAuth2 endpoint and returns the JSON object.
 * Failures follow docs/design/sdk-common-behavior.md section 6: network errors, 5xx and 429 are
 * `unavailable`; any other rejection is `unauthenticated`.
 */
export async function postForm(
  fetchFn: FetchFn,
  url: string,
  form: Record<string, string>,
  signal?: AbortSignal,
): Promise<Record<string, unknown>> {
  const timeout = AbortSignal.timeout(OAUTH_HTTP_TIMEOUT_MS);
  const combined = signal ? AbortSignal.any([signal, timeout]) : timeout;
  let res: Response;
  try {
    res = await fetchFn(url, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded", Accept: "application/json" },
      body: new URLSearchParams(form).toString(),
      signal: combined,
    });
  } catch (e) {
    if (signal?.aborted) throw signal.reason ?? e;
    throw new ConnectError(`token endpoint unreachable: ${errMessage(e)}`, Code.Unavailable, undefined, undefined, e);
  }
  const text = (await res.text()).slice(0, MAX_BODY_BYTES);
  if (!res.ok) {
    const code = res.status >= 500 || res.status === 429 ? Code.Unavailable : Code.Unauthenticated;
    throw new ConnectError(`token endpoint: ${oauthErrorText(text)} (http ${res.status})`, code);
  }
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    throw new ConnectError("token endpoint: malformed response", Code.Unavailable);
  }
  if (typeof body !== "object" || body === null || Array.isArray(body))
    throw new ConnectError("token endpoint: malformed response", Code.Unavailable);
  return body as Record<string, unknown>;
}

export function parseToken(body: Record<string, unknown>, now: () => number = Date.now): OAuthToken {
  const accessToken = body.access_token;
  if (typeof accessToken !== "string" || accessToken === "")
    throw new ConnectError("token endpoint: response has no access_token", Code.Unauthenticated);
  const expiresIn = body.expires_in;
  return {
    accessToken,
    refreshToken: typeof body.refresh_token === "string" && body.refresh_token !== "" ? body.refresh_token : undefined,
    expiresAtMs: typeof expiresIn === "number" && expiresIn > 0 ? now() + expiresIn * 1000 : undefined,
  };
}

function oauthErrorText(text: string): string {
  try {
    const e = JSON.parse(text) as { error?: string; error_description?: string };
    if (e.error) return e.error_description ? `${e.error}: ${e.error_description}` : e.error;
  } catch {
    // not JSON
  }
  return "request rejected";
}

export function errMessage(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
