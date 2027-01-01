import { ResourcePhase, type ResourceStatus } from "@minerva/api-client";

// Fixtures for the common ResourceStatus (ADR-0136), keyed by the legacy phase
// numbers the Build and Release fixtures used before.
const status = (phase: ResourcePhase, reason: string, message = ""): ResourceStatus =>
  ({ phase, reason, message }) as ResourceStatus;

/** 1 pending, 2 running, 3 succeeded, 4 failed. */
export function buildStatus(legacyPhase: 1 | 2 | 3 | 4, reason?: string, message?: string): ResourceStatus {
  switch (legacyPhase) {
    case 1:
      return status(ResourcePhase.IN_PROGRESS, reason ?? "Pending", message);
    case 2:
      return status(ResourcePhase.IN_PROGRESS, reason ?? "Running", message);
    case 3:
      return status(ResourcePhase.AVAILABLE, reason ?? "Succeeded", message);
    case 4:
      return status(ResourcePhase.FAILED, reason ?? "Failed", message);
  }
}

/** 1 pending, 2 rolling out, 3 active, 4 superseded, 5 failed. */
export function releaseStatus(legacyPhase: 1 | 2 | 3 | 4 | 5, reason?: string, message?: string): ResourceStatus {
  switch (legacyPhase) {
    case 1:
      return status(ResourcePhase.IN_PROGRESS, reason ?? "AwaitingPromotion", message);
    case 2:
      return status(ResourcePhase.IN_PROGRESS, reason ?? "RollingOut", message);
    case 3:
      return status(ResourcePhase.AVAILABLE, reason ?? "Active", message);
    case 4:
      return status(ResourcePhase.STOPPED, reason ?? "Superseded", message);
    case 5:
      return status(ResourcePhase.FAILED, reason ?? "Failed", message);
  }
}

interface ConditionFixture {
  type: string;
  status: string;
  reason?: string;
  message?: string;
}

/**
 * Mirrors pkg/resourcestatus.FromConditions so a fixture that only lists
 * conditions still carries the status the server would derive (ADR-0136).
 */
export function statusFromConditions(
  conditions: readonly ConditionFixture[] = [],
  suspended = false,
  noVersion = false,
): ResourceStatus {
  if (suspended) return status(ResourcePhase.STOPPED, "Suspended");
  if (noVersion) return status(ResourcePhase.STOPPED, "NoActiveVersion");
  const degraded = conditions.find((c) => c.type === "Degraded" && c.status === "True");
  if (degraded) return status(ResourcePhase.FAILED, degraded.reason || "Degraded", degraded.message ?? "");
  const ready = conditions.find((c) => c.type === "Ready");
  if (!ready) return status(ResourcePhase.IN_PROGRESS, "Pending");
  if (ready.status === "True") return status(ResourcePhase.AVAILABLE, "Ready");
  if (ready.reason === "NoActiveRelease" || ready.reason === "NoActiveVersion")
    return status(ResourcePhase.STOPPED, ready.reason, ready.message ?? "");
  return status(ResourcePhase.IN_PROGRESS, ready.reason || "NotReady", ready.message ?? "");
}

/** Adds the derived status to a resource fixture built from conditions. */
export function withDerivedStatus<
  T extends { conditions?: readonly ConditionFixture[]; suspended?: boolean; activeVersionRef?: string },
>(resource: T, options: { functionResource?: boolean } = {}): T & { status: ResourceStatus } {
  const noVersion = options.functionResource === true && (resource.activeVersionRef ?? "") === "";
  return { ...resource, status: statusFromConditions(resource.conditions, resource.suspended, noVersion) };
}
