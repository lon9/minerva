import { parseNotificationPayload } from "../../lib/live-refetch";

export interface AuditResourceTarget {
  /** In-app path of the screen that shows the resource. */
  path: string;
}

interface AuditResourceTargetInput {
  resourceType: string;
  resourceId: string;
  /** The audit event's `metadata` JSON; Environment-scoped recorders put `environment_id` in it. */
  metadata: string;
  projectId: string;
  org: string | undefined;
}

// Resource types the recorders emit (see each service's audit.go) that have a screen.
// Builds and Releases have no per-resource page, so they link to the list.
const SCREENS: Readonly<Record<string, (id: string) => string>> = {
  application: (id) => `applications/${id}`,
  function: (id) => `functions/${id}`,
  database: (id) => `databases/${id}`,
  build: () => "builds",
  release: () => "releases",
};

/**
 * The screen that shows the resource an audit event acted on (IMP-65). The event has
 * no Environment field; the recorders carry it in `metadata`, so a missing one yields
 * no link rather than a half-formed one. The resource may have been deleted since.
 */
export function auditResourceTarget(input: AuditResourceTargetInput): AuditResourceTarget | null {
  const { resourceType, resourceId, metadata, projectId, org } = input;
  if (!org || !projectId || !resourceId) return null;
  const screen = SCREENS[resourceType];
  if (!screen) return null;
  const environmentId = parseNotificationPayload(metadata).environment_id;
  if (typeof environmentId !== "string" || environmentId === "") return null;
  return { path: `/o/${org}/p/${projectId}/e/${environmentId}/${screen(resourceId)}` };
}
