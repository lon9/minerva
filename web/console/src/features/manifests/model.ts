import { ApplyStatus, type MissingSecret, PlanAction, type PlanManifestResponse } from "@minerva/api-client";

export const ACTION_KEYS: Record<number, string> = {
  [PlanAction.CREATE]: "manifests.action.create",
  [PlanAction.UPDATE]: "manifests.action.update",
  [PlanAction.REPLACE]: "manifests.action.replace",
  [PlanAction.UNCHANGED]: "manifests.action.unchanged",
};

export const STATUS_KEYS: Record<number, string> = {
  [ApplyStatus.CREATED]: "manifests.status.created",
  [ApplyStatus.UPDATED]: "manifests.status.updated",
  [ApplyStatus.UNCHANGED]: "manifests.status.unchanged",
  [ApplyStatus.PENDING]: "manifests.status.pending",
  [ApplyStatus.FAILED]: "manifests.status.failed",
  [ApplyStatus.SKIPPED]: "manifests.status.skipped",
};

/** Adding one value creates exactly the referenced version. */
export const canAddValue = (secret: MissingSecret): boolean => secret.nextVersion === secret.version;

export const hasReplacement = (plan: PlanManifestResponse): boolean =>
  plan.entries.some((e) => e.action === PlanAction.REPLACE);

/** Whether the reviewed plan can be applied with the values entered so far. */
export function canApply(plan: PlanManifestResponse, values: Record<string, string>): boolean {
  return (
    plan.hasChanges &&
    plan.disabledServices.length === 0 &&
    !hasReplacement(plan) &&
    plan.missingSecrets.every((s) => canAddValue(s) && (values[s.name] ?? "") !== "")
  );
}
