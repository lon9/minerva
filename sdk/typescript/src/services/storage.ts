import type { Client } from "../client.js";
import { StorageService } from "../gen/paas/storage/v1/storage_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isBlocked, isSettled } from "../status.js";
import { type In, listAll } from "./util.js";

/** 1:1 wrapper over StorageService. */
export function storageClient(client: Client) {
  const svc = client.service(StorageService);
  return {
    createBucket: (req: In<typeof svc.createBucket>) => svc.createBucket(req),
    getBucket: (req: In<typeof svc.getBucket>) => svc.getBucket(req),
    /** Waits until the Bucket settles or is blocked. */
    waitBucket: (req: In<typeof svc.getBucket>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => svc.getBucket(req, { signal }),
        (r) => isSettled(r.status) || isBlocked(r.status),
        poll,
      ),
    listBuckets: (req: Omit<In<typeof svc.listBuckets>, "pageToken">) =>
      listAll(req, async (r) => {
        const res = await svc.listBuckets(r);
        return { items: res.buckets, nextPageToken: res.nextPageToken };
      }),
    updateBucket: (req: In<typeof svc.updateBucket>) => svc.updateBucket(req),
    deleteBucket: async (req: In<typeof svc.deleteBucket>) => (await svc.deleteBucket(req)).bucket,
    restoreBucket: (req: In<typeof svc.restoreBucket>) => svc.restoreBucket(req),
    getStorageCredentials: (req: In<typeof svc.getStorageCredentials>) => svc.getStorageCredentials(req),
    putObject: async (req: In<typeof svc.putObject>) => (await svc.putObject(req)).object,
    getObject: (req: In<typeof svc.getObject>) => svc.getObject(req),
    listObjects: (req: Omit<In<typeof svc.listObjects>, "pageToken">) =>
      listAll(req, async (r) => {
        const res = await svc.listObjects(r);
        return { items: res.objects, nextPageToken: res.nextPageToken };
      }),
    getLimits: async (req: In<typeof svc.getLimits>) => (await svc.getLimits(req)).limits,
  };
}

export type StorageClient = ReturnType<typeof storageClient>;
