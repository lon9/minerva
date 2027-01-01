import type { Client } from "../client.js";
import { RoutingService } from "../gen/paas/routing/v1/routing_pb.js";
import { type PollOptions, pollUntil } from "../poll.js";
import { isBlocked, isSettled } from "../status.js";
import { type In, listAll } from "./util.js";

/** 1:1 wrapper over RoutingService (custom domains). */
export function routingClient(client: Client) {
  const svc = client.service(RoutingService);
  return {
    createCustomDomain: (req: In<typeof svc.createCustomDomain>) => svc.createCustomDomain(req),
    getCustomDomain: (req: In<typeof svc.getCustomDomain>) => svc.getCustomDomain(req),
    /** Waits until the domain settles. It stays in progress until its DNS records are published. */
    waitCustomDomain: (req: In<typeof svc.getCustomDomain>, poll: PollOptions = {}) =>
      pollUntil(
        (signal) => svc.getCustomDomain(req, { signal }),
        (r) => isSettled(r.status) || isBlocked(r.status),
        poll,
      ),
    listCustomDomains: (req: Omit<In<typeof svc.listCustomDomains>, "pageToken">) =>
      listAll(req, async (r) => {
        const res = await svc.listCustomDomains(r);
        return { items: res.customDomains, nextPageToken: res.nextPageToken };
      }),
    updateCustomDomain: (req: In<typeof svc.updateCustomDomain>) => svc.updateCustomDomain(req),
    verifyCustomDomain: (req: In<typeof svc.verifyCustomDomain>) => svc.verifyCustomDomain(req),
    deleteCustomDomain: async (req: In<typeof svc.deleteCustomDomain>) =>
      (await svc.deleteCustomDomain(req)).customDomain,
    getLimits: async (req: In<typeof svc.getLimits>) => (await svc.getLimits(req)).limits,
  };
}

export type RoutingClient = ReturnType<typeof routingClient>;
