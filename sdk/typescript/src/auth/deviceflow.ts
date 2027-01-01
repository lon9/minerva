import { Code, ConnectError } from "@connectrpc/connect";
import type { AuthOptions } from "./clientcredentials.js";
import { type OAuthToken, parseToken, postForm } from "./oauth.js";

export interface DeviceFlowConfig {
  /** Public OAuth2 client registered for the CLI (no secret). */
  clientId: string;
  deviceAuthUrl: string;
  tokenUrl: string;
  /** Typically `openid offline_access`. */
  scopes?: string[];
}

export interface DeviceAuthorization {
  deviceCode: string;
  userCode: string;
  verificationUri: string;
  verificationUriComplete?: string;
  expiresAtMs: number;
  intervalMs: number;
}

const DEFAULT_DEVICE_INTERVAL_S = 5;

/** RFC 8628 step 1: ask for a device code; show userCode/verificationUri to the user. */
export async function startDeviceLogin(
  cfg: DeviceFlowConfig,
  options: AuthOptions & { signal?: AbortSignal } = {},
): Promise<DeviceAuthorization> {
  const now = options.now ?? Date.now;
  const form: Record<string, string> = { client_id: cfg.clientId };
  if (cfg.scopes?.length) form.scope = cfg.scopes.join(" ");
  const b = await postForm(options.fetch ?? fetch, cfg.deviceAuthUrl, form, options.signal);
  if (typeof b.device_code !== "string" || typeof b.user_code !== "string")
    throw new ConnectError("device authorization: malformed response", Code.Unavailable);
  const verification = b.verification_uri ?? b.verification_url;
  if (typeof verification !== "string")
    throw new ConnectError("device authorization: malformed response", Code.Unavailable);
  const expiresIn = typeof b.expires_in === "number" ? b.expires_in : 300;
  const interval = typeof b.interval === "number" && b.interval > 0 ? b.interval : DEFAULT_DEVICE_INTERVAL_S;
  return {
    deviceCode: b.device_code,
    userCode: b.user_code,
    verificationUri: verification,
    verificationUriComplete: typeof b.verification_uri_complete === "string" ? b.verification_uri_complete : undefined,
    expiresAtMs: now() + expiresIn * 1000,
    intervalMs: interval * 1000,
  };
}

/** RFC 8628 step 3: poll the token endpoint until the user approves, denies, or the code expires. */
export async function waitForDeviceLogin(
  cfg: DeviceFlowConfig,
  auth: DeviceAuthorization,
  options: AuthOptions & { signal?: AbortSignal; sleep?: (ms: number, signal?: AbortSignal) => Promise<void> } = {},
): Promise<OAuthToken> {
  const now = options.now ?? Date.now;
  const sleep = options.sleep ?? defaultSleep;
  let intervalMs = auth.intervalMs;
  for (;;) {
    options.signal?.throwIfAborted();
    if (now() >= auth.expiresAtMs) throw new ConnectError("device code expired", Code.DeadlineExceeded);
    await sleep(intervalMs, options.signal);
    try {
      const body = await postForm(
        options.fetch ?? fetch,
        cfg.tokenUrl,
        {
          grant_type: "urn:ietf:params:oauth:grant-type:device_code",
          device_code: auth.deviceCode,
          client_id: cfg.clientId,
        },
        options.signal,
      );
      return parseToken(body, now);
    } catch (e) {
      const pending = pendingReason(e);
      if (pending === "authorization_pending") continue;
      if (pending === "slow_down") {
        intervalMs += 5000;
        continue;
      }
      throw e;
    }
  }
}

function pendingReason(e: unknown): string | undefined {
  if (!(e instanceof ConnectError)) return undefined;
  const m = /token endpoint: (authorization_pending|slow_down)/.exec(e.rawMessage);
  return m?.[1];
}

function defaultSleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason);
    const onAbort = () => {
      clearTimeout(t);
      reject(signal?.reason);
    };
    const t = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}
