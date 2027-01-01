import { create } from "@bufbuild/protobuf";
import { ClusterInfoSchema } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { isNearFull, isPlacementStopped, stateChanges, summarizeClusters, usagePercent } from "./model";

const cluster = (overrides: Record<string, unknown>) =>
  create(ClusterInfoSchema, {
    clusterId: "c",
    state: "ACTIVE",
    placementUnits: 80,
    capacityUnits: 100,
    functionPlacement: 8,
    functionCapacity: 10,
    ...overrides,
  });

describe("clusters model", () => {
  it("computes the reserved share of capacity, capped at 100", () => {
    expect(usagePercent(cluster({ reservedUnits: 25 }))).toBe(25);
    expect(usagePercent(cluster({ reservedUnits: 140 }))).toBe(100);
  });

  it("treats a cluster without capacity as full only when something is reserved", () => {
    expect(usagePercent(cluster({ capacityUnits: 0, reservedUnits: 0 }))).toBe(0);
    expect(usagePercent(cluster({ capacityUnits: 0, reservedUnits: 3 }))).toBe(100);
  });

  it("flags clusters at 90% or more as nearly full", () => {
    expect(isNearFull(cluster({ reservedUnits: 89 }))).toBe(false);
    expect(isNearFull(cluster({ reservedUnits: 90 }))).toBe(true);
  });

  it("flags a cluster whose Functions are nearly full even with units to spare", () => {
    expect(isNearFull(cluster({ reservedUnits: 9, reservedFunctions: 8 }))).toBe(false);
    expect(isNearFull(cluster({ reservedUnits: 9, reservedFunctions: 9 }))).toBe(true);
  });

  it("stops new Projects once either placement line is reached", () => {
    expect(isPlacementStopped(cluster({ reservedUnits: 79, reservedFunctions: 7 }))).toBe(false);
    expect(isPlacementStopped(cluster({ reservedUnits: 80 }))).toBe(true);
    expect(isPlacementStopped(cluster({ reservedUnits: 8, reservedFunctions: 8 }))).toBe(true);
  });

  it("offers only the allowed state changes, activation only with a current check", () => {
    expect(stateChanges(cluster({ state: "STANDBY", verified: true }))).toEqual([
      { to: "ACTIVE", allowed: true },
      { to: "DRAINING", allowed: true },
    ]);
    expect(stateChanges(cluster({ state: "ACTIVE", verified: false }))).toEqual([{ to: "DRAINING", allowed: true }]);
    expect(stateChanges(cluster({ state: "DRAINING", verified: false }))).toEqual([{ to: "ACTIVE", allowed: false }]);
    expect(stateChanges(cluster({ state: "something-new" }))).toEqual([]);
  });

  it("counts draining and nearly full clusters", () => {
    const summary = summarizeClusters([
      cluster({ clusterId: "a", reservedUnits: 95 }),
      cluster({ clusterId: "b", state: "DRAINING", reservedUnits: 10 }),
      cluster({ clusterId: "c", reservedUnits: 10 }),
    ]);
    expect(summary).toEqual({ total: 3, draining: 1, nearFull: 1 });
  });
});
