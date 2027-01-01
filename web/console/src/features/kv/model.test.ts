import { KVEvictionPolicy, KVPlan, type KVStore, ResourcePhase } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { buildUpdate, dropsContents, endpointLabel, isInFlight, phaseKey, statusProblem } from "./model";

const store = (overrides: Partial<KVStore> = {}): KVStore =>
  ({
    kvStoreId: "kv-1",
    displayName: "cache",
    plan: KVPlan.KV_PLAN_SMALL,
    evictionPolicy: KVEvictionPolicy.KV_EVICTION_POLICY_ALLKEYS_LRU,
    suspended: false,
    ...overrides,
  }) as KVStore;

describe("phaseKey", () => {
  it.each([
    [undefined, "", "kv.phase.pending"],
    [ResourcePhase.IN_PROGRESS, "Provisioning", "kv.phase.provisioning"],
    [ResourcePhase.IN_PROGRESS, "Updating", "kv.phase.updating"],
    [ResourcePhase.IN_PROGRESS, "", "kv.phase.updating"],
    [ResourcePhase.AVAILABLE, "", "kv.phase.ready"],
    [ResourcePhase.STOPPED, "", "kv.phase.stopped"],
    [ResourcePhase.FAILED, "", "kv.phase.failed"],
    [ResourcePhase.DELETING, "", "kv.phase.deleting"],
  ])("maps %s/%s to %s", (phase, reason, key) => {
    expect(phaseKey(phase, reason)).toBe(key);
  });
});

describe("isInFlight", () => {
  it("is true while provisioning and false once ready", () => {
    expect(isInFlight(store({ status: { phase: ResourcePhase.IN_PROGRESS } as KVStore["status"] }))).toBe(true);
    expect(isInFlight(store({ status: { phase: ResourcePhase.AVAILABLE } as KVStore["status"] }))).toBe(false);
  });

  it("is true while a stop or start has been asked for but the phase has not caught up", () => {
    // Right after StopKVStore the spec says suspended while the Reconciler still reports Ready.
    const stopping = store({ suspended: true, status: { phase: ResourcePhase.AVAILABLE } as KVStore["status"] });
    const starting = store({ suspended: false, status: { phase: ResourcePhase.STOPPED } as KVStore["status"] });
    expect(isInFlight(stopping)).toBe(true);
    expect(isInFlight(starting)).toBe(true);
  });

  it("is false once the phase matches the requested power state", () => {
    const stopped = store({ suspended: true, status: { phase: ResourcePhase.STOPPED } as KVStore["status"] });
    expect(isInFlight(stopped)).toBe(false);
  });
});

describe("endpointLabel", () => {
  it("is empty without an endpoint and host:port with one", () => {
    expect(endpointLabel(store())).toBe("");
    const withEndpoint = store({ status: { endpoint: { host: "kv-1", port: 6379 } } as KVStore["status"] });
    expect(endpointLabel(withEndpoint)).toBe("kv-1:6379");
  });
});

describe("statusProblem", () => {
  it("joins reason and message", () => {
    expect(statusProblem(store())).toBe("");
    expect(statusProblem(store({ status: { reason: "OOM", message: "" } as KVStore["status"] }))).toBe("OOM");
    expect(statusProblem(store({ status: { reason: "OOM", message: "killed" } as KVStore["status"] }))).toBe(
      "OOM: killed",
    );
  });
});

describe("buildUpdate", () => {
  it("names only the fields that changed", () => {
    const current = store();
    expect(
      buildUpdate(current, {
        displayName: "cache",
        plan: KVPlan.KV_PLAN_SMALL,
        evictionPolicy: KVEvictionPolicy.KV_EVICTION_POLICY_ALLKEYS_LRU,
      }).paths,
    ).toEqual([]);
    const changed = buildUpdate(current, {
      displayName: "renamed",
      plan: KVPlan.KV_PLAN_MEDIUM,
      evictionPolicy: KVEvictionPolicy.KV_EVICTION_POLICY_NOEVICTION,
    });
    expect(changed.paths).toEqual(["display_name", "plan", "eviction_policy"]);
    expect(changed.resource).toEqual({
      displayName: "renamed",
      plan: KVPlan.KV_PLAN_MEDIUM,
      evictionPolicy: KVEvictionPolicy.KV_EVICTION_POLICY_NOEVICTION,
    });
  });
});

describe("dropsContents", () => {
  it("is true for a plan or eviction change only", () => {
    expect(dropsContents(["display_name"])).toBe(false);
    expect(dropsContents(["plan"])).toBe(true);
    expect(dropsContents(["display_name", "eviction_policy"])).toBe(true);
  });
});
