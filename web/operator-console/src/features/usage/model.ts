import type { UsageRecord } from "@minerva/api-client";
import { convertQuantity } from "@minerva/shell";

const SECONDS_PER_MINUTE = 60;
const SECONDS_PER_HOUR = 3600;
const SECONDS_PER_DAY = 86400;
const MINUTES_PER_HOUR = 60;
const HOURS_PER_DAY = 24;
const MILLIS_PER_SECOND = 1000;
const SIGNIFICANT_DIGITS = 3;

// The meters the catalog records (metering-service-design.md 3章) and the unit each is stored in.
export const METERS = [
  "compute_cpu",
  "compute_memory",
  "build",
  "registry_storage",
  "object_storage",
  "database_storage",
  "volume_storage",
] as const;

/** A missing quantity means no complete data; it is shown as `missingLabel` and never as 0. */
export function formatQuantity(unit: string, quantity: string | undefined, missingLabel: string): string {
  if (quantity === undefined) return missingLabel;
  const { value, unit: displayUnit } = convertQuantity(unit, quantity);
  return `${Number(value.toPrecision(SIGNIFICANT_DIGITS))} ${displayUnit}`;
}

/** How far behind a collector is, as "2d 7h" / "1h 30m" / "5m"; `neverLabel` when it has not run successfully. */
export function formatLag(seconds: bigint | undefined, neverLabel: string): string {
  if (seconds === undefined) return neverLabel;
  const total = Number(seconds);
  const minutes = Math.floor(total / SECONDS_PER_MINUTE) % MINUTES_PER_HOUR;
  const hours = Math.floor(total / SECONDS_PER_HOUR) % HOURS_PER_DAY;
  const days = Math.floor(total / SECONDS_PER_DAY);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

export const RANGE_DAYS = { "7d": 7, "30d": 30, "90d": 90 } as const;
export type RangeKey = keyof typeof RANGE_DAYS;

/** The last N UTC days including today: [start of day N-1 ago, start of tomorrow). */
export function rangeSeconds(key: RangeKey, nowSeconds: number): { startSeconds: number; endSeconds: number } {
  const endSeconds = (Math.floor(nowSeconds / SECONDS_PER_DAY) + 1) * SECONDS_PER_DAY;
  return { startSeconds: endSeconds - RANGE_DAYS[key] * SECONDS_PER_DAY, endSeconds };
}

const CSV_HEADER = [
  "project_id",
  "cluster_id",
  "service",
  "meter",
  "period_start",
  "organization_id",
  "quantity",
  "unit",
  "complete",
  "incomplete_hours",
];

function csvCell(value: string): string {
  return /[",\n]/.test(value) ? `"${value.replaceAll('"', '""')}"` : value;
}

function isoSeconds(seconds: bigint): string {
  return new Date(Number(seconds) * MILLIS_PER_SECOND).toISOString().replace(".000Z", "Z");
}

export function usageRecordsToCsv(records: readonly UsageRecord[]): string {
  const lines = [CSV_HEADER.join(",")];
  for (const r of records) {
    lines.push(
      [
        r.projectId,
        r.clusterId,
        r.service,
        r.meter,
        r.periodStartTime ? isoSeconds(r.periodStartTime.seconds) : "",
        r.organizationId,
        r.quantity ?? "",
        r.unit,
        String(r.complete),
        String(r.incompleteHours),
      ]
        .map(csvCell)
        .join(","),
    );
  }
  return `${lines.join("\n")}\n`;
}
