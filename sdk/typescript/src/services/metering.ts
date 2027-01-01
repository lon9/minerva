import type { Client } from "../client.js";
import { MeteringService } from "../gen/paas/metering/v1/metering_pb.js";
import type { In } from "./util.js";

/** 1:1 wrapper over MeteringService. */
export function meteringClient(client: Client) {
  const svc = client.service(MeteringService);
  return {
    getProjectUsage: (req: In<typeof svc.getProjectUsage>) => svc.getProjectUsage(req),
    getOrganizationProjectUsage: (req: In<typeof svc.getOrganizationProjectUsage>) =>
      svc.getOrganizationProjectUsage(req),
    listMeters: async (req: In<typeof svc.listMeters>) => (await svc.listMeters(req)).meters,
  };
}

export type MeteringClient = ReturnType<typeof meteringClient>;
