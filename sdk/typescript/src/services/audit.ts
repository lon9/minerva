import type { Client } from "../client.js";
import { AuditService } from "../gen/paas/audit/v1/audit_pb.js";
import { type In, listAll } from "./util.js";

/** 1:1 wrapper over AuditService (the user-facing read side; ingest is for trusted services). */
export function auditClient(client: Client) {
  const svc = client.service(AuditService);
  return {
    listAuditEvents: (req: Omit<In<typeof svc.listAuditEvents>, "pageToken">) =>
      listAll(req, async (r) => {
        const res = await svc.listAuditEvents(r);
        return { items: res.events, nextPageToken: res.nextPageToken };
      }),
    getAuditEvent: (req: In<typeof svc.getAuditEvent>) => svc.getAuditEvent(req),
    getRetentionPolicy: (req: In<typeof svc.getRetentionPolicy>) => svc.getRetentionPolicy(req),
    updateRetentionPolicy: (req: In<typeof svc.updateRetentionPolicy>) => svc.updateRetentionPolicy(req),
    getArchiveSigningKeys: async (req: In<typeof svc.getArchiveSigningKeys>) =>
      (await svc.getArchiveSigningKeys(req)).keys,
  };
}

export type AuditClient = ReturnType<typeof auditClient>;
