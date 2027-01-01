import { ResourcePhase, type ResourceStatus } from "@minerva/api-client";

// Anything that reports a phase: a ResourceStatus, or a status message such as the Database's that
// carries more beside it.
type Phased = { phase: ResourcePhase } | undefined;

import type { StatusTone } from "@minerva/ui";

// The one terminal-state rule (ADR-0136): settled phases are AVAILABLE, FAILED,
// STOPPED and DELETED; IN_PROGRESS and DELETING are still moving. Screens
// decide from this, never from a per-resource enum.
export function isSettled(status: Phased): boolean {
  switch (status?.phase) {
    case ResourcePhase.AVAILABLE:
    case ResourcePhase.FAILED:
    case ResourcePhase.STOPPED:
    case ResourcePhase.DELETED:
      return true;
    default:
      return false;
  }
}

export function isInFlight(status: Phased): boolean {
  return status?.phase === ResourcePhase.IN_PROGRESS || status?.phase === ResourcePhase.DELETING;
}

export function isFailed(status: Phased): boolean {
  return status?.phase === ResourcePhase.FAILED;
}

// In-progress reasons that nothing but the user's own change (another image,
// port or limit) moves forward. Mirrors sdk/go/status.Blocked, which the CLI's
// --wait already treats as a failure; the Console shows them the same way.
const BLOCKED_REASONS: ReadonlySet<string> = new Set([
  "NonRootRequired",
  "ImagePullFailed",
  "ReadinessProbeFailed",
  "OutOfMemory",
  "CrashLoop",
]);

// The same for a deletion: the user removes what refuses it, or an operator retries the cleanup.
const BLOCKED_DELETION_REASONS: ReadonlySet<string> = new Set(["DeletionBlocked", "AwaitingOperator"]);

export function isBlocked(status: ResourceStatus | undefined): boolean {
  if (status?.phase === ResourcePhase.DELETING) return BLOCKED_DELETION_REASONS.has(status.reason);
  return status?.phase === ResourcePhase.IN_PROGRESS && BLOCKED_REASONS.has(status.reason);
}

export function isAvailable(status: Phased): boolean {
  return status?.phase === ResourcePhase.AVAILABLE;
}

// phaseTone is the one phase -> colour mapping every badge uses.
export function phaseTone(status: Phased): StatusTone {
  switch (status?.phase) {
    case ResourcePhase.AVAILABLE:
      return "success";
    case ResourcePhase.FAILED:
      return "destructive";
    case ResourcePhase.IN_PROGRESS:
      return "info";
    case ResourcePhase.DELETING:
    case ResourcePhase.DELETED:
      return "muted";
    default:
      return "neutral";
  }
}

// statusDetail is "Reason: message" for a failed or waiting resource, "" when
// the server sent neither.
export function statusDetail(status: ResourceStatus | undefined): string {
  if (!status?.reason) return status?.message ?? "";
  return status.message ? `${status.reason}: ${status.message}` : status.reason;
}
