import type { Client } from "../client.js";
import { RegistryService } from "../gen/paas/registry/v1/registry_pb.js";
import { type In, listAll } from "./util.js";

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over RegistryService. */
export function registryClient(client: Client) {
  const svc = client.service(RegistryService);
  return {
    listRepositories: (req: ListOf<typeof svc.listRepositories>) =>
      listAll(req, async (r) => {
        const res = await svc.listRepositories(r);
        return { items: res.repositories, nextPageToken: res.nextPageToken };
      }),
    listTags: (req: ListOf<typeof svc.listTags>) =>
      listAll(req, async (r) => {
        const res = await svc.listTags(r);
        return { items: res.tags, nextPageToken: res.nextPageToken };
      }),
    /** Deletes the repository and returns how many tags went with it. */
    deleteRepository: async (req: In<typeof svc.deleteRepository>): Promise<number> =>
      (await svc.deleteRepository(req)).deletedTagCount,
    deleteTag: async (req: In<typeof svc.deleteTag>): Promise<void> => {
      await svc.deleteTag(req);
    },
  };
}

export type RegistryClient = ReturnType<typeof registryClient>;
