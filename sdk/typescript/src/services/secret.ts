import { clone, type MessageInitShape } from "@bufbuild/protobuf";
import type { Client } from "../client.js";
import {
  type AccessSecretVersionRequestSchema,
  type AccessSecretVersionResponse,
  AccessSecretVersionResponseSchema,
  SecretService,
} from "../gen/paas/secret/v1/secret_pb.js";
import { ExpiringCache } from "./secret-cache.js";
import { type In, listAll } from "./util.js";

export const DEFAULT_SECRET_CACHE_TTL_MS = 60_000;
/** The most values one client keeps in memory. */
export const MAX_SECRET_CACHE_ENTRIES = 1000;

export interface SecretClientOptions {
  /**
   * How long accessSecretVersion serves a value from memory (default 60 s), so a rotation or a
   * revoked permission takes up to that long to be seen. 0 turns the cache off.
   */
  cacheTtlMs?: number;
  /** Replaces Date.now, for tests of cache expiry. */
  now?: () => number;
}

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;
type AccessRequest = MessageInitShape<typeof AccessSecretVersionRequestSchema>;

/**
 * The cache ignores who read a value: use one client per principal, or a TTL of 0 when the
 * credentials differ from call to call.
 *
 * 1:1 wrapper over SecretService, plus an in-memory cache of accessed values
 * (docs/design/sdk-common-behavior.md section 10). addSecretVersion is not idempotent and is never
 * retried.
 */
export function secretClient(client: Client, options: SecretClientOptions = {}) {
  const svc = client.service(SecretService);
  const ttl = options.cacheTtlMs ?? DEFAULT_SECRET_CACHE_TTL_MS;
  const now = options.now ?? Date.now;
  const cache = new ExpiringCache<AccessSecretVersionResponse>(MAX_SECRET_CACHE_ENTRIES, now);
  const copy = (res: AccessSecretVersionResponse) => clone(AccessSecretVersionResponseSchema, res);

  const accessSecretVersion = async (req: AccessRequest): Promise<AccessSecretVersionResponse> => {
    if (ttl <= 0) return svc.accessSecretVersion(req);
    const key = JSON.stringify([req.projectId ?? "", req.secretName ?? "", req.version ?? 0]);
    // The lifetime counts from the start of the fetch, never from its end.
    const start = now();
    const hit = cache.get(key);
    if (hit) return copy(hit);
    const response = await svc.accessSecretVersion(req);
    cache.set(key, copy(response), start + ttl);
    return response;
  };

  return {
    createSecret: (req: In<typeof svc.createSecret>) => svc.createSecret(req),
    getSecret: (req: In<typeof svc.getSecret>) => svc.getSecret(req),
    listSecrets: (req: ListOf<typeof svc.listSecrets>) =>
      listAll(req, async (r) => {
        const res = await svc.listSecrets(r);
        return { items: res.secrets, nextPageToken: res.nextPageToken };
      }),
    updateSecret: (req: In<typeof svc.updateSecret>) => svc.updateSecret(req),
    deleteSecret: async (req: In<typeof svc.deleteSecret>) => (await svc.deleteSecret(req)).secret,
    restoreSecret: (req: In<typeof svc.restoreSecret>) => svc.restoreSecret(req),
    addSecretVersion: (req: In<typeof svc.addSecretVersion>) => svc.addSecretVersion(req),
    listSecretVersions: (req: ListOf<typeof svc.listSecretVersions>) =>
      listAll(req, async (r) => {
        const res = await svc.listSecretVersions(r);
        return { items: res.versions, nextPageToken: res.nextPageToken };
      }),
    enableSecretVersion: (req: In<typeof svc.enableSecretVersion>) => svc.enableSecretVersion(req),
    disableSecretVersion: (req: In<typeof svc.disableSecretVersion>) => svc.disableSecretVersion(req),
    destroySecretVersion: (req: In<typeof svc.destroySecretVersion>) => svc.destroySecretVersion(req),
    accessSecretVersion,
  };
}

export type SecretClient = ReturnType<typeof secretClient>;
