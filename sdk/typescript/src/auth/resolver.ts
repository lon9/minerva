import { access } from "node:fs/promises";
import { Code, ConnectError } from "@connectrpc/connect";
import type { TokenSource } from "../client.js";
import {
  type AuthOptions,
  EXPIRY_DELTA_MS,
  type ServiceAccountConfig,
  ServiceAccountTokenSource,
} from "./clientcredentials.js";
import type { Credentials, Store } from "./credentials.js";
import { type OAuthToken, parseToken, postForm } from "./oauth.js";
import { untilAborted } from "./sharedrequest.js";
import { DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH, WorkloadIdentity } from "./workloadidentity.js";

export const ENV_SERVICE_ACCOUNT_CLIENT_ID = "MINERVA_SERVICE_ACCOUNT_CLIENT_ID";
export const ENV_SERVICE_ACCOUNT_CLIENT_SECRET = "MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET";

export interface ResolverOptions extends AuthOptions {
  /** Selects the saved profile (priorities 4 and 5). */
  profile?: string;
  store?: Store;
  /** Priority 1: used as is; env and saved credentials are not consulted. */
  serviceAccount?: ServiceAccountConfig;
  /** OAuth2 token endpoint; used for env/saved ServiceAccounts and User refresh. */
  tokenUrl?: string;
  /** Public OAuth2 client used to refresh a User's access token. */
  deviceFlowClientId?: string;
  /** Gateway origin for the Workload Identity exchange (priority 3). */
  gatewayUrl?: string;
  /** Projected token path; defaults to DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH. */
  workloadIdentityTokenPath?: string;
  env?: NodeJS.ProcessEnv;
}

// Refreshes are serialized per store file + profile across Resolver instances in this process.
const refreshes = new Map<string, Promise<string>>();

/**
 * Resolves a bearer token in this order (sdk-common-behavior.md section 1):
 * explicit ServiceAccount, env vars, Workload Identity (token file present), saved ServiceAccount,
 * saved User refresh_token.
 */
export class Resolver implements TokenSource {
  private sa?: { key: string; source: ServiceAccountTokenSource };
  private wi?: WorkloadIdentity;
  private readonly now: () => number;

  constructor(private readonly o: ResolverOptions = {}) {
    this.now = o.now ?? Date.now;
  }

  async token(signal?: AbortSignal): Promise<string> {
    const env = this.o.env ?? process.env;
    if (this.o.serviceAccount) return this.saToken(this.o.serviceAccount, signal);
    const id = env[ENV_SERVICE_ACCOUNT_CLIENT_ID];
    const secret = env[ENV_SERVICE_ACCOUNT_CLIENT_SECRET];
    if (id && secret) return this.saToken(this.fromTokenUrl(id, secret), signal);
    const wiPath = this.o.workloadIdentityTokenPath ?? DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH;
    if (this.o.gatewayUrl && (await exists(wiPath))) {
      this.wi ??= new WorkloadIdentity(this.o.gatewayUrl, wiPath, this.o);
      return this.wi.token(signal);
    }
    const { store, profile } = this.o;
    if (store && profile) {
      const saved = await store.load(profile).catch((e) => {
        throw new ConnectError(
          `no saved credentials for profile "${profile}"; run \`minerva auth login\`: ${(e as Error).message}`,
          Code.Unauthenticated,
          undefined,
          undefined,
          e,
        );
      });
      if (saved.serviceAccountClientId)
        return this.saToken(
          this.fromTokenUrl(saved.serviceAccountClientId, saved.serviceAccountClientSecret ?? ""),
          signal,
        );
      return this.userToken(signal);
    }
    throw new ConnectError(
      `no credentials configured; run \`minerva auth login\` or set ${ENV_SERVICE_ACCOUNT_CLIENT_ID}/${ENV_SERVICE_ACCOUNT_CLIENT_SECRET}`,
      Code.Unauthenticated,
    );
  }

  private fromTokenUrl(clientId: string, clientSecret: string): ServiceAccountConfig {
    return { clientId, clientSecret, tokenUrl: this.o.tokenUrl ?? "" };
  }

  private saToken(cfg: ServiceAccountConfig, signal?: AbortSignal): Promise<string> {
    const key = JSON.stringify([cfg.clientId, cfg.clientSecret, cfg.tokenUrl, cfg.audience, cfg.scopes]);
    if (this.sa?.key !== key) this.sa = { key, source: new ServiceAccountTokenSource(cfg, this.o) };
    return this.sa.source.token(signal);
  }

  private async userToken(signal?: AbortSignal): Promise<string> {
    const { store, profile } = this.o as Required<Pick<ResolverOptions, "store" | "profile">>;
    const creds = await store.load(profile);
    if (this.valid(creds)) return creds.accessToken as string;
    signal?.throwIfAborted();
    const key = `${store.path}\0${profile}`;
    let p = refreshes.get(key);
    if (!p) {
      p = this.refresh().finally(() => refreshes.delete(key));
      refreshes.set(key, p);
    }
    return untilAborted(p, signal);
  }

  private valid(c: { accessToken?: string; expiry?: string }): boolean {
    return !!c.accessToken && !!c.expiry && this.now() < Date.parse(c.expiry) - EXPIRY_DELTA_MS;
  }

  /**
   * Runs once per profile at a time, with other processes kept out by the store's lock: Hydra revokes the
   * whole login when a refresh token is presented twice.
   */
  private refresh(): Promise<string> {
    const { store, profile } = this.o as Required<Pick<ResolverOptions, "store" | "profile">>;
    return store.locked((save) => this.refreshLocked(store, profile, save));
  }

  /** Re-reads the store so a refresh that just finished, here or in another process, is reused. */
  private async refreshLocked(
    store: Store,
    profile: string,
    save: (profile: string, creds: Credentials) => Promise<void>,
  ): Promise<string> {
    const fresh = await store.load(profile);
    if (this.valid(fresh)) return fresh.accessToken as string;
    if (!fresh.refreshToken)
      throw new ConnectError(
        `profile "${profile}" has no refresh_token; run \`minerva auth login\``,
        Code.Unauthenticated,
      );
    let tok: OAuthToken;
    try {
      const body = await postForm(this.o.fetch ?? fetch, this.o.tokenUrl ?? "", {
        grant_type: "refresh_token",
        refresh_token: fresh.refreshToken,
        client_id: this.o.deviceFlowClientId ?? "",
      });
      tok = parseToken(body, this.now);
    } catch (e) {
      if (e instanceof ConnectError)
        throw new ConnectError(`refresh user access token: ${e.rawMessage}`, e.code, undefined, undefined, e);
      throw e;
    }
    try {
      await save(profile, {
        refreshToken: tok.refreshToken ?? fresh.refreshToken, // Hydra may not rotate
        accessToken: tok.accessToken,
        expiry: tok.expiresAtMs === undefined ? undefined : new Date(tok.expiresAtMs).toISOString(),
      });
    } catch (e) {
      throw new ConnectError(
        `persist refreshed credentials: ${(e as Error).message}`,
        Code.Unauthenticated,
        undefined,
        undefined,
        e,
      );
    }
    return tok.accessToken;
  }
}

async function exists(path: string): Promise<boolean> {
  try {
    await access(path);
    return true;
  } catch {
    return false;
  }
}
