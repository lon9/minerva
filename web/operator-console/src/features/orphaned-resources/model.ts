import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import type { OrphanedResource, OrphanKindCount } from "@minerva/api-client";

const MS_PER_MINUTE = 60_000;
const MS_PER_HOUR = 60 * MS_PER_MINUTE;
const MS_PER_DAY = 24 * MS_PER_HOUR;

/** Total orphans across kinds. The counts are complete even when the list is cut off. */
export function totalOrphans(counts: readonly OrphanKindCount[]): number {
  return counts.reduce((sum, c) => sum + c.count, 0);
}

/** i18n key naming which owner Project Service no longer has, for the "Missing" column. */
export function missingOwners(resource: OrphanedResource): string {
  if (resource.projectMissing && resource.environmentMissing) return "orphanedResources.missing.projectAndEnvironment";
  return resource.projectMissing ? "orphanedResources.missing.project" : "orphanedResources.missing.environment";
}

/** An empty kind means "all kinds". */
export function filterByKind(resources: readonly OrphanedResource[], kind: string): OrphanedResource[] {
  return kind === "" ? [...resources] : resources.filter((r) => r.kind === kind);
}

/** Time since creation as "2d" / "5h" / "30m" / "<1m"; a dash when the CRD has no timestamp. */
export function formatAge(createdAt: Timestamp | undefined, now: Date): string {
  if (!createdAt) return "—";
  const ageMs = now.getTime() - timestampDate(createdAt).getTime();
  if (ageMs >= MS_PER_DAY) return `${Math.floor(ageMs / MS_PER_DAY)}d`;
  if (ageMs >= MS_PER_HOUR) return `${Math.floor(ageMs / MS_PER_HOUR)}h`;
  if (ageMs >= MS_PER_MINUTE) return `${Math.floor(ageMs / MS_PER_MINUTE)}m`;
  return "<1m";
}
