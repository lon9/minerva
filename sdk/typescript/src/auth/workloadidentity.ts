import { readFile } from "node:fs/promises";
import { Code, ConnectError } from "@connectrpc/connect";
import type { TokenSource } from "../client.js";
import type { AuthOptions } from "./clientcredentials.js";
import { errMessage, OAUTH_HTTP_TIMEOUT_MS } from "./oauth.js";

export const DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH = "/var/run/secrets/minerva/workload-identity/token";

const PROCEDURE = "paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken";
const REFRESH_MARGIN_MS = 60_000;
const RETRY_INTERVAL_MS = 10_000;
const MAX_BODY_BYTES = 1 << 20;

const NOT_ROTATED_NAME = "ProjectedTokenNotRotatedError";

/** The cached access token expired and the projected token on disk is the one already exchanged. Code: unavailable; retry shortly. */
export function projectedTokenNotRotated(): ConnectError {
  const e = new ConnectError("projected token has not been rotated since its last exchange", Code.Unavailable);
  e.name = NOT_ROTATED_NAME;
  return e;
}

/** True for the error projectedTokenNotRotated() builds (subclassing ConnectError does not survive instanceof). */
export function isProjectedTokenNotRotated(e: unknown): boolean {
  return e instanceof ConnectError && e.name === NOT_ROTATED_NAME;
}

/**
 * Exchanges the projected Kubernetes token for a short-lived access token (sdk-common-behavior.md
 * section 5). A projected token's jti can be exchanged once, so the cache is required: this never
 * sends the same projected token twice.
 */
export class WorkloadIdentity implements TokenSource {
  private readonly baseUrl: string;
  private readonly fetchFn: typeof fetch;
  private readonly now: () => number;
  private token_ = "";
  private expiresAt = 0;
  private exchanged = "";
  private retryAt = 0;
  private lock: Promise<unknown> = Promise.resolve();

  constructor(
    baseUrl: string,
    private readonly tokenPath: string = DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH,
    options: AuthOptions = {},
  ) {
    this.baseUrl = baseUrl.replace(/\/+$/, "");
    this.fetchFn = options.fetch ?? fetch;
    this.now = options.now ?? Date.now;
  }

  token(signal?: AbortSignal): Promise<string> {
    const run = this.lock.then(() => this.resolve(signal));
    this.lock = run.catch(() => undefined);
    return run;
  }

  private async resolve(signal?: AbortSignal): Promise<string> {
    const now = this.now();
    if (this.token_ && now < this.expiresAt - REFRESH_MARGIN_MS) return this.token_;
    const usable = this.token_ !== "" && now < this.expiresAt;
    if (usable && now < this.retryAt) return this.token_;
    let projected: string;
    try {
      projected = (await readFile(this.tokenPath, "utf8")).trim();
    } catch (e) {
      throw new Error(`read projected token: ${errMessage(e)}`, { cause: e });
    }
    if (projected === this.exchanged) {
      if (usable) return this.token_;
      throw projectedTokenNotRotated();
    }
    try {
      const { token, expiresAt } = await this.exchange(projected, signal);
      this.token_ = token;
      this.expiresAt = expiresAt;
      this.exchanged = projected;
      return token;
    } catch (e) {
      if (usable && !signal?.aborted) {
        this.retryAt = now + RETRY_INTERVAL_MS;
        return this.token_;
      }
      throw e;
    }
  }

  private async exchange(projected: string, signal?: AbortSignal) {
    const timeout = AbortSignal.timeout(OAUTH_HTTP_TIMEOUT_MS);
    let res: Response;
    try {
      res = await this.fetchFn(`${this.baseUrl}/${PROCEDURE}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ projectedToken: projected }),
        signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
      });
    } catch (e) {
      if (signal?.aborted) throw signal.reason ?? e;
      throw new ConnectError(
        `exchange workload identity token: ${errMessage(e)}`,
        Code.Unavailable,
        undefined,
        undefined,
        e,
      );
    }
    const text = (await res.text()).slice(0, MAX_BODY_BYTES);
    if (!res.ok) {
      const code = res.status >= 500 || res.status === 429 ? Code.Unavailable : Code.Unauthenticated;
      throw new ConnectError(`exchange workload identity token: ${connectJsonError(res.status, text)}`, code);
    }
    let body: { accessToken?: unknown; expiresInSeconds?: unknown };
    try {
      body = JSON.parse(text);
    } catch {
      throw malformed();
    }
    const seconds = Number(body?.expiresInSeconds);
    if (typeof body?.accessToken !== "string" || body.accessToken === "" || !Number.isInteger(seconds))
      throw malformed();
    return { token: body.accessToken, expiresAt: this.now() + seconds * 1000 };
  }
}

function malformed(): ConnectError {
  return new ConnectError("exchange workload identity token: malformed response", Code.Unavailable);
}

/** Renders a Connect error body as `code: message (http N)`; anything else as `http N`. */
export function connectJsonError(status: number, text: string): string {
  try {
    const e = JSON.parse(text) as { code?: string; message?: string };
    if (e?.code) return `${e.code}: ${e.message ?? ""} (http ${status})`;
  } catch {
    // not JSON
  }
  return `http ${status}`;
}
