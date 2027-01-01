import { type Database, DatabasePlan, ResourcePhase, type ResourceStatus } from "@minerva/api-client";
import { currentLocale, formatDateTime } from "@minerva/i18n";
import { isInFlight as isStatusInFlight } from "../../lib/resource-status";

// The plans and their storage caps mirror database-service-design.md 4章; the server enforces them.
export const PLAN_OPTIONS: ReadonlyArray<{ plan: DatabasePlan; label: string; maxStorageGb: number }> = [
  { plan: DatabasePlan.NANO, label: "Nano", maxStorageGb: 10 },
  { plan: DatabasePlan.SMALL, label: "Small", maxStorageGb: 100 },
  { plan: DatabasePlan.MEDIUM, label: "Medium", maxStorageGb: 500 },
];

export const POSTGRES_VERSIONS = ["16", "17", "18", "19"] as const;
export const DEFAULT_POSTGRES_VERSION = "17";

// pgvector, by the name PostgreSQL gives it. The only extension the platform has to enable itself.
export const VECTOR_EXTENSION = "vector";

export function hasVector(db: Database): boolean {
  return db.extensions.includes(VECTOR_EXTENSION);
}

export function planLabel(plan: DatabasePlan): string {
  return PLAN_OPTIONS.find((option) => option.plan === plan)?.label ?? "";
}

export function planMaxStorageGb(plan: DatabasePlan): number {
  return PLAN_OPTIONS.find((option) => option.plan === plan)?.maxStorageGb ?? 0;
}

/**
 * The `databases.phase.*` key for a Database status (ADR-0136). IN_PROGRESS is "provisioning" until
 * the first Ready and "updating" afterwards (a stop or start in flight, a resize, an upgrade); the
 * server says which in `reason`. A Database with no status yet is pending.
 */
export function phaseKey(phase: ResourcePhase | undefined, reason = ""): string {
  switch (phase) {
    case ResourcePhase.IN_PROGRESS:
      return `databases.phase.${reason === "Provisioning" ? "provisioning" : "updating"}`;
    case ResourcePhase.AVAILABLE:
      return "databases.phase.ready";
    case ResourcePhase.STOPPED:
      return "databases.phase.stopped";
    case ResourcePhase.FAILED:
      return "databases.phase.failed";
    case ResourcePhase.DELETING:
      return "databases.phase.deleting";
    default:
      return "databases.phase.pending";
  }
}

// A Database is still moving while it is provisioning, updating (a stop or start in flight, a
// resize, an upgrade) or being deleted (ADR-0102: poll until it settles). The rule is the shared one.
export function isInFlight(db: Database): boolean {
  return isStatusInFlight(db.status);
}

export function endpointLabel(db: Database): string {
  const endpoint = db.status?.endpoint;
  if (endpoint === undefined || endpoint.host === "") return "";
  return `${endpoint.host}:${endpoint.port}`;
}

/** The `databases.backups.phase.*` key for a backup status; empty when the status is unknown. */
export function backupPhaseKey(status: ResourceStatus | undefined): string {
  switch (status?.phase) {
    case ResourcePhase.IN_PROGRESS:
      return status.reason === "Running" ? "databases.backups.phase.running" : "databases.backups.phase.pending";
    case ResourcePhase.AVAILABLE:
      return "databases.backups.phase.completed";
    case ResourcePhase.FAILED:
      return "databases.backups.phase.failed";
    default:
      return "";
  }
}

export interface DatabaseForm {
  displayName: string;
  version: string;
  plan: DatabasePlan;
  storageGb: number;
  highAvailability: boolean;
  deletionProtection: boolean;
  vector: boolean;
}

// DatabaseChanges is the subset of Database fields UpdateDatabase accepts in its field mask.
export interface DatabaseChanges {
  displayName?: string;
  version?: string;
  plan?: DatabasePlan;
  storageGb?: number;
  highAvailability?: boolean;
  deletionProtection?: boolean;
  extensions?: string[];
}

// buildUpdate compares the form to the Database and returns the fields UpdateDatabase should
// change: the server applies only the paths named in the field mask.
export function buildUpdate(current: Database, form: DatabaseForm): { resource: DatabaseChanges; paths: string[] } {
  const resource: DatabaseChanges = {};
  const paths: string[] = [];
  if (form.displayName !== current.displayName) {
    resource.displayName = form.displayName;
    paths.push("display_name");
  }
  if (form.version !== current.version) {
    resource.version = form.version;
    paths.push("version");
  }
  if (form.plan !== current.plan) {
    resource.plan = form.plan;
    paths.push("plan");
  }
  if (form.storageGb !== current.storageGb) {
    resource.storageGb = form.storageGb;
    paths.push("storage_gb");
  }
  if (form.highAvailability !== current.highAvailability) {
    resource.highAvailability = form.highAvailability;
    paths.push("high_availability");
  }
  if (form.deletionProtection !== current.deletionProtection) {
    resource.deletionProtection = form.deletionProtection;
    paths.push("deletion_protection");
  }
  // Extensions can only be added, so an unchecked box never removes one.
  if (form.vector && !hasVector(current)) {
    resource.extensions = [...current.extensions, VECTOR_EXTENSION];
    paths.push("extensions");
  }
  return { resource, paths };
}

// datetimeLocalToTimestampInit turns an <input type="datetime-local"> value (local time) into the
// init shape of a protobuf Timestamp. Empty means "the latest point", so it stays unset.
export function datetimeLocalToTimestampInit(value: string): { seconds: bigint; nanos: number } | undefined {
  if (value === "") return undefined;
  const ms = new Date(value).getTime();
  if (Number.isNaN(ms)) throw new Error(`"${value}" is not a valid date and time`);
  return { seconds: BigInt(Math.floor(ms / 1000)), nanos: 0 };
}

export function formatTimestamp(ts: { seconds: bigint } | undefined): string {
  if (ts === undefined) return "";
  return formatDateTime(Number(ts.seconds) * 1000, currentLocale());
}

const BYTE_UNITS = ["KiB", "MiB", "GiB", "TiB"] as const;

export function formatBytes(bytes: bigint): string {
  if (bytes < 1024n) return `${bytes} B`;
  let value = Number(bytes) / 1024;
  let unit = 0;
  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value.toFixed(1)} ${BYTE_UNITS[unit]}`;
}
