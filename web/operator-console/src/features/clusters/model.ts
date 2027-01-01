import type { ClusterInfo } from "@minerva/api-client";

/** At or above this share of a capacity line a cluster is "nearly full": existing Projects are about to be refused more resources. */
export const NEAR_FULL_PERCENT = 90;

function sharePercent(reserved: number, capacity: number): number {
  if (capacity <= 0) return reserved > 0 ? 100 : 0;
  return Math.min(100, Math.round((reserved / capacity) * 100));
}

/** Reserved share of the units capacity, 0-100. A cluster with no capacity reads as full only when something is reserved. */
export function usagePercent(cluster: Pick<ClusterInfo, "reservedUnits" | "capacityUnits">): number {
  return sharePercent(cluster.reservedUnits, cluster.capacityUnits);
}

export function isNearFull(
  cluster: Pick<ClusterInfo, "reservedUnits" | "capacityUnits" | "reservedFunctions" | "functionCapacity">,
): boolean {
  return (
    usagePercent(cluster) >= NEAR_FULL_PERCENT ||
    sharePercent(cluster.reservedFunctions, cluster.functionCapacity) >= NEAR_FULL_PERCENT
  );
}

/** True at either placement line (ADR-0146): no new Project is placed here, whatever the state. */
export function isPlacementStopped(
  cluster: Pick<ClusterInfo, "reservedUnits" | "placementUnits" | "reservedFunctions" | "functionPlacement">,
): boolean {
  return cluster.reservedUnits >= cluster.placementUnits || cluster.reservedFunctions >= cluster.functionPlacement;
}

export type ClusterTargetState = "ACTIVE" | "DRAINING";

export interface ClusterStateChange {
  to: ClusterTargetState;
  /** False when the server would refuse it: only a verified cluster becomes ACTIVE (ADR-0146). */
  allowed: boolean;
}

const NEXT_STATES: Readonly<Record<string, readonly ClusterTargetState[]>> = {
  STANDBY: ["ACTIVE", "DRAINING"],
  ACTIVE: ["DRAINING"],
  DRAINING: ["ACTIVE"],
};

/** The state changes offered for a cluster. An unknown state offers none. */
export function stateChanges(cluster: Pick<ClusterInfo, "state" | "verified">): ClusterStateChange[] {
  return (NEXT_STATES[cluster.state] ?? []).map((to) => ({ to, allowed: to !== "ACTIVE" || cluster.verified }));
}

export interface ClusterSummary {
  total: number;
  draining: number;
  nearFull: number;
}

export function summarizeClusters(clusters: readonly ClusterInfo[]): ClusterSummary {
  return {
    total: clusters.length,
    draining: clusters.filter((c) => c.state === "DRAINING").length,
    nearFull: clusters.filter(isNearFull).length,
  };
}
