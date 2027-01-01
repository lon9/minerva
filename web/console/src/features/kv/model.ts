import { KVEvictionPolicy, KVPlan, type KVStore, ResourcePhase } from "@minerva/api-client";
import { isInFlight as isStatusInFlight } from "../../lib/resource-status";

// The plans and their maxmemory mirror kv-service-design.md 4章; the server enforces them.
export const PLAN_OPTIONS: ReadonlyArray<{ plan: KVPlan; label: string; maxMemoryMb: number }> = [
  { plan: KVPlan.KV_PLAN_NANO, label: "Nano", maxMemoryMb: 64 },
  { plan: KVPlan.KV_PLAN_SMALL, label: "Small", maxMemoryMb: 256 },
  { plan: KVPlan.KV_PLAN_MEDIUM, label: "Medium", maxMemoryMb: 1024 },
];

export const DEFAULT_PLAN = KVPlan.KV_PLAN_NANO;

// `key` is the i18n suffix (kv.eviction.<key>); the first option is the server's default.
export const EVICTION_OPTIONS: ReadonlyArray<{ policy: KVEvictionPolicy; key: string }> = [
  { policy: KVEvictionPolicy.KV_EVICTION_POLICY_ALLKEYS_LRU, key: "allkeysLru" },
  { policy: KVEvictionPolicy.KV_EVICTION_POLICY_VOLATILE_LRU, key: "volatileLru" },
  { policy: KVEvictionPolicy.KV_EVICTION_POLICY_NOEVICTION, key: "noeviction" },
];

export const DEFAULT_EVICTION = KVEvictionPolicy.KV_EVICTION_POLICY_ALLKEYS_LRU;

export function planLabel(plan: KVPlan): string {
  return PLAN_OPTIONS.find((option) => option.plan === plan)?.label ?? "";
}

export function evictionKey(policy: KVEvictionPolicy): string {
  return EVICTION_OPTIONS.find((option) => option.policy === policy)?.key ?? "";
}

/**
 * The `kv.phase.*` key for a KVStore status (ADR-0136). IN_PROGRESS is "provisioning" until the
 * first Ready and "updating" afterwards (a stop, start, plan change or credential rotation in
 * flight); the server says which in `reason`. A KVStore with no status yet is pending.
 */
export function phaseKey(phase: ResourcePhase | undefined, reason = ""): string {
  switch (phase) {
    case ResourcePhase.IN_PROGRESS:
      return `kv.phase.${reason === "Provisioning" ? "provisioning" : "updating"}`;
    case ResourcePhase.AVAILABLE:
      return "kv.phase.ready";
    case ResourcePhase.STOPPED:
      return "kv.phase.stopped";
    case ResourcePhase.FAILED:
      return "kv.phase.failed";
    case ResourcePhase.DELETING:
      return "kv.phase.deleting";
    default:
      return "kv.phase.pending";
  }
}

// A KVStore is still moving while it is provisioning, updating or being deleted (ADR-0102: poll
// until it settles). The rule is the shared one.
// A stop or start is also in flight while the requested power state and the reported phase
// disagree: StopKVStore sets `suspended` at once, but the Reconciler needs a moment before it
// reports Stopping, and without this the page would keep showing Ready and stop polling.
export function isInFlight(store: KVStore): boolean {
  if (isStatusInFlight(store.status)) return true;
  const phase = store.status?.phase;
  if (phase === ResourcePhase.AVAILABLE) return store.suspended;
  if (phase === ResourcePhase.STOPPED) return !store.suspended;
  return false;
}

export function endpointLabel(store: KVStore): string {
  const endpoint = store.status?.endpoint;
  if (endpoint === undefined || endpoint.host === "") return "";
  return `${endpoint.host}:${endpoint.port}`;
}

/** Why the KVStore is not healthy, as "reason: message"; empty when nothing is reported. */
export function statusProblem(store: KVStore): string {
  const reason = store.status?.reason ?? "";
  const message = store.status?.message ?? "";
  if (reason === "") return message;
  return message === "" ? reason : `${reason}: ${message}`;
}

export interface KVForm {
  displayName: string;
  plan: KVPlan;
  evictionPolicy: KVEvictionPolicy;
}

// KVChanges is the subset of KVStore fields UpdateKVStore accepts in its update_mask.
export interface KVChanges {
  displayName?: string;
  plan?: KVPlan;
  evictionPolicy?: KVEvictionPolicy;
}

/** What a change loses: a plan or eviction change recreates the Pod, and the data is in memory only. */
export function dropsContents(paths: readonly string[]): boolean {
  return paths.includes("plan") || paths.includes("eviction_policy");
}

// buildUpdate compares the form to the KVStore and returns the fields UpdateKVStore should change:
// the server applies only the paths named in the update mask.
export function buildUpdate(current: KVStore, form: KVForm): { resource: KVChanges; paths: string[] } {
  const resource: KVChanges = {};
  const paths: string[] = [];
  if (form.displayName !== current.displayName) {
    resource.displayName = form.displayName;
    paths.push("display_name");
  }
  if (form.plan !== current.plan) {
    resource.plan = form.plan;
    paths.push("plan");
  }
  if (form.evictionPolicy !== current.evictionPolicy) {
    resource.evictionPolicy = form.evictionPolicy;
    paths.push("eviction_policy");
  }
  return { resource, paths };
}
