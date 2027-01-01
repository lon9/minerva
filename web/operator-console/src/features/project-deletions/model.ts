import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type ProjectDeletionEdge,
  ProjectDeletionEdgeKind,
  type ProjectDeletionTask,
  type ProjectDeletionTaskCounts,
  ProjectDeletionTaskState,
  ProjectState,
  type ResourceStatus,
} from "@minerva/api-client";

// The detail screen refreshes every 5 seconds while the Project can still
// change on its own - DELETE_REQUESTED turns DELETING when the grace period
// ends, DELETING advances as tasks finish - and stops otherwise: DELETED is
// final and nothing else changes without an operator action, which
// invalidates the query itself.
export const DETAIL_POLL_INTERVAL_MS = 5000;

const MS_PER_MINUTE = 60_000;
const MS_PER_HOUR = 60 * MS_PER_MINUTE;
const MS_PER_DAY = 24 * MS_PER_HOUR;

export interface TaskStateStyle {
  /** i18n key of the state's name. */
  labelKey: string;
  className: string;
}

const TASK_STATE_STYLES: Record<ProjectDeletionTaskState, TaskStateStyle> = {
  [ProjectDeletionTaskState.UNSPECIFIED]: {
    labelKey: "projectDeletions.taskState.unknown",
    className: "bg-muted text-muted-foreground border-border",
  },
  [ProjectDeletionTaskState.PENDING]: {
    labelKey: "projectDeletions.taskState.pending",
    className: "bg-muted text-foreground border-border",
  },
  [ProjectDeletionTaskState.IN_PROGRESS]: {
    labelKey: "projectDeletions.taskState.inProgress",
    className: "bg-info-muted text-info border-info/40",
  },
  [ProjectDeletionTaskState.DONE]: {
    labelKey: "projectDeletions.taskState.done",
    className: "bg-success-muted text-success border-success/40",
  },
  [ProjectDeletionTaskState.FAILED]: {
    labelKey: "projectDeletions.taskState.failed",
    className: "bg-destructive-muted text-destructive border-destructive/60 font-semibold",
  },
  [ProjectDeletionTaskState.SKIPPED]: {
    labelKey: "projectDeletions.taskState.skipped",
    className: "bg-warning-muted text-warning border-warning/40",
  },
};

export function taskStateStyle(state: ProjectDeletionTaskState): TaskStateStyle {
  return TASK_STATE_STYLES[state] ?? TASK_STATE_STYLES[ProjectDeletionTaskState.UNSPECIFIED];
}

/**
 * Time left before a DELETE_REQUESTED Project's grace period ends, as "3d 5h" /
 * "5h 30m" / "12m"; `expiredLabel` is the translated text once it has passed.
 */
export function formatGraceRemaining(expiresAt: Timestamp | undefined, now: Date, expiredLabel: string): string {
  if (!expiresAt) return "—";
  const remainingMs = timestampDate(expiresAt).getTime() - now.getTime();
  if (remainingMs <= 0) return expiredLabel;
  if (remainingMs >= MS_PER_DAY) {
    const days = Math.floor(remainingMs / MS_PER_DAY);
    const hours = Math.floor((remainingMs % MS_PER_DAY) / MS_PER_HOUR);
    return `${days}d ${hours}h`;
  }
  if (remainingMs >= MS_PER_HOUR) {
    const hours = Math.floor(remainingMs / MS_PER_HOUR);
    const minutes = Math.floor((remainingMs % MS_PER_HOUR) / MS_PER_MINUTE);
    return `${hours}h ${minutes}m`;
  }
  return `${Math.floor(remainingMs / MS_PER_MINUTE)}m`;
}

/** The Project's cleanup needs an operator (a task FAILED, or it stalled past the alert threshold). */
export function isAwaitingOperator(status: ResourceStatus | undefined): boolean {
  return status?.reason === "AwaitingOperator";
}

export function hasFailedTask(counts: ProjectDeletionTaskCounts | undefined): boolean {
  return (counts?.failed ?? 0) > 0;
}

export function taskCountsTotal(counts: ProjectDeletionTaskCounts | undefined): number {
  if (!counts) return 0;
  return counts.pending + counts.inProgress + counts.done + counts.failed + counts.skipped;
}

export function pollIntervalFor(state: ProjectState | undefined): number | false {
  return state === ProjectState.DELETING || state === ProjectState.DELETE_REQUESTED ? DETAIL_POLL_INTERVAL_MS : false;
}

export interface DeletionDagNode {
  id: string;
  stage: number;
  state: ProjectDeletionTaskState;
  attempts: number;
  lastError: string;
  skippedBy: string;
  skipReason: string;
  updatedAt: Timestamp | undefined;
}

export interface DeletionDagEdge {
  id: string;
  source: string;
  target: string;
  dashed: boolean;
}

export interface DeletionDag {
  nodes: DeletionDagNode[];
  edges: DeletionDagEdge[];
}

/**
 * Turns the cascade's tasks and dependency edges into a drawable DAG. Edges
 * point dependent -> dependency, the same direction the RPC reports them and
 * the order the cascade runs in (dependents are deleted first); SOFT ones are
 * dashed. Nodes are ordered by stage, then name, for a stable layout input.
 */
export function toDeletionDag(tasks: ProjectDeletionTask[], edges: ProjectDeletionEdge[]): DeletionDag {
  const nodes = tasks
    .map((task) => ({
      id: task.serviceName,
      stage: task.stage,
      state: task.state,
      attempts: task.attempts,
      lastError: task.lastError,
      skippedBy: task.skippedBy,
      skipReason: task.skipReason,
      updatedAt: task.updateTime,
    }))
    .sort((a, b) => a.stage - b.stage || a.id.localeCompare(b.id));
  const nodeIds = new Set(nodes.map((node) => node.id));

  return {
    nodes,
    edges: edges
      .filter((edge) => nodeIds.has(edge.fromService) && nodeIds.has(edge.toService))
      .map((edge) => ({
        id: `${edge.fromService}->${edge.toService}`,
        source: edge.fromService,
        target: edge.toService,
        dashed: edge.kind === ProjectDeletionEdgeKind.SOFT || edge.kind === ProjectDeletionEdgeKind.CLEANUP,
      })),
  };
}

/** The Project state's enum name ("DELETING"), as the Operator sees it in the API. */
export function projectStateName(state: ProjectState): string {
  return ProjectState[state] ?? "UNKNOWN";
}

/** The i18n key for a Project state's label, so the screens never show the enum name. */
export function projectStateLabelKey(state: ProjectState): string {
  switch (state) {
    case ProjectState.DELETE_REQUESTED:
      return "projectDeletions.states.deleteRequested";
    case ProjectState.DELETING:
      return "projectDeletions.states.deleting";
    case ProjectState.DELETED:
      return "projectDeletions.states.deleted";
    default:
      return "projectDeletions.states.unknown";
  }
}

/** Tasks that no longer need the cascade: DONE and SKIPPED both unblock dependents. */
export function settledTaskCount(counts: ProjectDeletionTaskCounts | undefined): number {
  return (counts?.done ?? 0) + (counts?.skipped ?? 0);
}
