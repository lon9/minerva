import type { TokenSource } from "../client.js";
import { type FetchFn, type OAuthToken, parseToken, postForm } from "./oauth.js";
import { untilAborted } from "./sharedrequest.js";

/** Audience the gateway requires of every access token (sdk-common-behavior.md section 2). */
export const GATEWAY_AUDIENCE = "minerva-gateway";

/** Tokens are renewed this long before expiry (same margin as golang.org/x/oauth2). */
export const EXPIRY_DELTA_MS = 10_000;

export interface ServiceAccountConfig {
  clientId: string;
  clientSecret: string;
  tokenUrl: string;
  scopes?: string[];
  /** Token `aud`; defaults to GATEWAY_AUDIENCE. */
  audience?: string;
}

export interface AuthOptions {
  fetch?: FetchFn;
  now?: () => number;
}

/** Client Credentials grant (RFC 6749 section 4.4). */
export async function getServiceAccountToken(
  cfg: ServiceAccountConfig,
  options: AuthOptions & { signal?: AbortSignal } = {},
): Promise<OAuthToken> {
  const now = options.now ?? Date.now;
  const form: Record<string, string> = {
    grant_type: "client_credentials",
    client_id: cfg.clientId,
    client_secret: cfg.clientSecret,
    audience: cfg.audience || GATEWAY_AUDIENCE,
  };
  if (cfg.scopes?.length) form.scope = cfg.scopes.join(" ");
  const body = await postForm(options.fetch ?? fetch, cfg.tokenUrl, form, options.signal);
  return parseToken(body, now);
}

/** Caches a ServiceAccount token until shortly before it expires; concurrent callers share one request. */
export class ServiceAccountTokenSource implements TokenSource {
  private cached?: OAuthToken;
  private inflight?: Promise<OAuthToken>;
  private readonly now: () => number;

  constructor(
    private readonly cfg: ServiceAccountConfig,
    private readonly options: AuthOptions = {},
  ) {
    this.now = options.now ?? Date.now;
  }

  async token(signal?: AbortSignal): Promise<string> {
    const c = this.cached;
    if (c && (c.expiresAtMs === undefined || this.now() < c.expiresAtMs - EXPIRY_DELTA_MS)) return c.accessToken;
    signal?.throwIfAborted();
    this.inflight ??= getServiceAccountToken(this.cfg, this.options)
      .then((t) => {
        this.cached = t;
        return t;
      })
      .finally(() => {
        this.inflight = undefined;
      });
    return (await untilAborted(this.inflight, signal)).accessToken;
  }
}
