import { ResourcePhase, type ResourceStatus } from "./gen/paas/common/v1/status_pb.js";

/** True when the resource will not change on its own: Available, Failed, Stopped or Deleted (sdk/go/status.Settled). */
export function isSettled(s: Pick<ResourceStatus, "phase"> | undefined): boolean {
  switch (s?.phase) {
    case ResourcePhase.AVAILABLE:
    case ResourcePhase.FAILED:
    case ResourcePhase.STOPPED:
    case ResourcePhase.DELETED:
      return true;
    default:
      return false;
  }
}

/** In-progress reasons that only the user's own change moves forward (sdk/go/status.blockedReasons). */
const BLOCKED_REASONS: ReadonlySet<string> = new Set([
  "NonRootRequired",
  "ImagePullFailed",
  "ReadinessProbeFailed",
  "OutOfMemory",
  "CrashLoop",
]);

/** The same for a deletion: the user removes what refuses it, or an operator retries the cleanup. */
const BLOCKED_DELETION_REASONS: ReadonlySet<string> = new Set(["DeletionBlocked", "AwaitingOperator"]);

/** True when the resource is still moving but only a person's action finishes it; waiters stop instead of timing out. */
export function isBlocked(s: Pick<ResourceStatus, "phase" | "reason"> | undefined): boolean {
  if (s?.phase === ResourcePhase.DELETING) return BLOCKED_DELETION_REASONS.has(s.reason);
  return s?.phase === ResourcePhase.IN_PROGRESS && BLOCKED_REASONS.has(s.reason);
}
