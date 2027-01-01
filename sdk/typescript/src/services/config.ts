import type { Client } from "../client.js";
import { ConfigService } from "../gen/paas/config/v1/config_pb.js";
import { type In, listAll } from "./util.js";

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over ConfigService. Secret values are write-only: responses carry key names only. */
export function configClient(client: Client) {
  const svc = client.service(ConfigService);
  return {
    createConfigRevision: (req: In<typeof svc.createConfigRevision>) => svc.createConfigRevision(req),
    getConfigRevision: (req: In<typeof svc.getConfigRevision>) => svc.getConfigRevision(req),
    listConfigRevisions: (req: ListOf<typeof svc.listConfigRevisions>) =>
      listAll(req, async (r) => {
        const res = await svc.listConfigRevisions(r);
        return { items: res.configRevisions, nextPageToken: res.nextPageToken };
      }),
    /** Fails with FAILED_PRECONDITION while a Release still references the revision. */
    deleteConfigRevision: async (req: In<typeof svc.deleteConfigRevision>): Promise<void> => {
      await svc.deleteConfigRevision(req);
    },
  };
}

export type ConfigClient = ReturnType<typeof configClient>;
