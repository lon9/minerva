import type { Client } from "../client.js";
import { OrganizationService } from "../gen/paas/organization/v1/organization_pb.js";
import { type In, listAll } from "./util.js";

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/** 1:1 wrapper over OrganizationService. */
export function organizationClient(client: Client) {
  const svc = client.service(OrganizationService);
  return {
    createOrganization: (req: In<typeof svc.createOrganization>) => svc.createOrganization(req),
    getOrganization: (req: In<typeof svc.getOrganization>) => svc.getOrganization(req),
    listOrganizations: (req: ListOf<typeof svc.listOrganizations> = {}) =>
      listAll(req, async (r) => {
        const res = await svc.listOrganizations(r);
        return { items: res.organizations, nextPageToken: res.nextPageToken };
      }),
    addMember: (req: In<typeof svc.addMember>) => svc.addMember(req),
    removeMember: async (req: In<typeof svc.removeMember>): Promise<void> => {
      await svc.removeMember(req);
    },
    listMembers: (req: ListOf<typeof svc.listMembers>) =>
      listAll(req, async (r) => {
        const res = await svc.listMembers(r);
        return { items: res.members, nextPageToken: res.nextPageToken };
      }),
  };
}

export type OrganizationClient = ReturnType<typeof organizationClient>;
