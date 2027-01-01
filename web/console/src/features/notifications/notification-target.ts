import { parseNotificationPayload } from "../../lib/live-refetch";

export type NotificationTargetKind = "application" | "build" | "function" | "database";

export interface NotificationTarget {
  /** The name the resource had when the event happened, where the sender gave one. */
  name?: string;
  kind: NotificationTargetKind;
  /** The resource id the notification is about. */
  id: string;
  /** In-app path of the screen that shows the resource. */
  path: string;
}

interface NotificationTargetInput {
  /** The Notification's `payload` JSON. */
  payload: string;
  projectId: string;
  /** The Organization path segment of the page the link is shown on; notifications carry no Organization. */
  org: string | undefined;
}

// Payload keys in priority order: a rollout event carries both an Application and a
// Release, and the Application detail is the screen that lists the Release.
const TARGET_KEYS: readonly { key: string; kind: NotificationTargetKind; screen: (id: string) => string }[] = [
  { key: "application_id", kind: "application", screen: (id) => `applications/${id}` },
  { key: "function_id", kind: "function", screen: (id) => `functions/${id}` },
  { key: "database_id", kind: "database", screen: (id) => `databases/${id}` },
  { key: "build_id", kind: "build", screen: () => "builds" },
];

/**
 * The resource a notification is about, with the screen that shows it (IMP-65).
 * The payload is only a hint (ADR-0102), so a missing key or Environment yields
 * no link rather than a half-formed one. A bare id resolves the same as `name-id`.
 */
export function notificationTarget({ payload, projectId, org }: NotificationTargetInput): NotificationTarget | null {
  if (!org || !projectId) return null;
  const fields = parseNotificationPayload(payload);
  const environmentId = fields.environment_id;
  if (typeof environmentId !== "string" || environmentId === "") return null;
  for (const { key, kind, screen } of TARGET_KEYS) {
    const id = fields[key];
    if (typeof id === "string" && id !== "") {
      const name = typeof fields.name === "string" && fields.name !== "" ? fields.name : undefined;
      return { kind, id, name, path: `/o/${org}/p/${projectId}/e/${environmentId}/${screen(id)}` };
    }
  }
  return null;
}
