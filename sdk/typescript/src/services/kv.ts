import type { Client } from "../client.js";
import { KVService } from "../gen/paas/kv/v1/kv_pb.js";
import { type PollOptions, pollUntil, pollUntilGone } from "../poll.js";
import { isSettled } from "../status.js";
import { DEFAULT_CREATE_RETRY } from "./application.js";
import { type In, listAll, type RetryOptions, retryUnavailable } from "./util.js";

export interface KvClientOptions {
  createRetry?: RetryOptions;
}

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over KVService. */
export function kvClient(client: Client, options: KvClientOptions = {}) {
  const svc = client.service(KVService);
  const retry = options.createRetry ?? DEFAULT_CREATE_RETRY;
  const getKVStore = (req: In<typeof svc.getKVStore>, signal?: AbortSignal) => svc.getKVStore(req, { signal });

  return {
    createKVStore: (req: In<typeof svc.createKVStore>) => retryUnavailable(() => svc.createKVStore(req), retry),
    getKVStore: (req: In<typeof svc.getKVStore>) => svc.getKVStore(req),
    /** Waits until it is gone; rejects when the deletion is blocked. */
    waitKVStoreDeleted: (req: In<typeof svc.getKVStore>, poll: PollOptions = {}) =>
      pollUntilGone((signal) => getKVStore(req, signal), poll),
    listKVStores: (req: ListOf<typeof svc.listKVStores>) =>
      listAll(req, async (r) => {
        const res = await svc.listKVStores(r);
        return { items: res.kvStores, nextPageToken: res.nextPageToken };
      }),
    updateKVStore: (req: In<typeof svc.updateKVStore>) => svc.updateKVStore(req),
    deleteKVStore: (req: In<typeof svc.deleteKVStore>) => svc.deleteKVStore(req),
    stopKVStore: (req: In<typeof svc.stopKVStore>) => svc.stopKVStore(req),
    startKVStore: (req: In<typeof svc.startKVStore>) => svc.startKVStore(req),
    getConnectionInfo: (req: In<typeof svc.getConnectionInfo>) => svc.getConnectionInfo(req),
    readKVCredentials: (req: In<typeof svc.readKVCredentials>) => svc.readKVCredentials(req),
    rotateKVCredentials: (req: In<typeof svc.rotateKVCredentials>) => svc.rotateKVCredentials(req),

    /** Waits until the KVStore settles (Available/Failed/Stopped/Deleted) and returns it. */
    waitKVStore: (req: In<typeof svc.getKVStore>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => getKVStore(req, signal),
        (k) => isSettled(k.status),
        poll,
      ),
  };
}

export type KvClient = ReturnType<typeof kvClient>;
