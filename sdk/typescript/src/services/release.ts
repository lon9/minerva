import type { Client } from "../client.js";
import { ReleaseService } from "../gen/paas/release/v1/release_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isBlocked, isSettled } from "../status.js";
import { type In, listAll } from "./util.js";

/** 1:1 wrapper over ReleaseService. */
export function releaseClient(client: Client) {
  const svc = client.service(ReleaseService);
  const getRelease = (req: In<typeof svc.getRelease>, signal?: AbortSignal) => svc.getRelease(req, { signal });
  return {
    createRelease: (req: In<typeof svc.createRelease>) => svc.createRelease(req),
    getRelease: (req: In<typeof svc.getRelease>) => getRelease(req),
    listReleases: (req: Omit<In<typeof svc.listReleases>, "pageToken">) =>
      listAll(req, async (r) => {
        const res = await svc.listReleases(r);
        return { items: res.releases, nextPageToken: res.nextPageToken };
      }),
    promoteRelease: (req: In<typeof svc.promoteRelease>) => svc.promoteRelease(req),
    rollbackRelease: (req: In<typeof svc.rollbackRelease>) => svc.rollbackRelease(req),
    /**
     * Waits until the release settles (Available/Failed/Stopped), or is blocked on something only the user
     * can fix (NonRootRequired, ImagePullFailed, ...). Call it after `promoteRelease`; a Failed release is
     * returned, not thrown.
     */
    waitRelease: (req: In<typeof svc.getRelease>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => getRelease(req, signal),
        (r) => isSettled(r.status) || isBlocked(r.status),
        poll,
      ),
  };
}

export type ReleaseClient = ReturnType<typeof releaseClient>;
