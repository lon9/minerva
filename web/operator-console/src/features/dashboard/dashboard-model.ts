import {
  type AccessRequest,
  AccessRequestStatus,
  type IdentityProvider,
  type ProjectDeletionSummary,
  ProjectState,
} from "@minerva/api-client";
import { hasFailedTask } from "../project-deletions/model";

export interface DeletionSummary {
  /** DELETE_REQUESTED: still inside the grace period, restorable. */
  graceActive: number;
  /** DELETING: the cascade is running. */
  cascading: number;
  /** DELETING with a FAILED task: stuck until an Operator retries or skips it. */
  failed: number;
}

export function countPendingAccessRequests(requests: readonly AccessRequest[]): number {
  return requests.filter((request) => request.status === AccessRequestStatus.PENDING).length;
}

export function summarizeProjectDeletions(deletions: readonly ProjectDeletionSummary[]): DeletionSummary {
  const deleting = deletions.filter((deletion) => deletion.state === ProjectState.DELETING);
  return {
    graceActive: deletions.filter((deletion) => deletion.state === ProjectState.DELETE_REQUESTED).length,
    cascading: deleting.length,
    failed: deleting.filter((deletion) => hasFailedTask(deletion.taskCounts)).length,
  };
}

export function summarizeIdentityProviders(providers: readonly IdentityProvider[]): {
  enabled: number;
  disabled: number;
} {
  const enabled = providers.filter((provider) => provider.enabled).length;
  return { enabled, disabled: providers.length - enabled };
}
