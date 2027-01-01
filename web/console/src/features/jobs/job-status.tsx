import { type Job, type JobRun, ResourcePhase, type ResourceStatus } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { StatusBadge } from "@minerva/ui";
import React from "react";
import { isBlocked, isInFlight, phaseTone, statusDetail } from "../../lib/resource-status";

const PHASE_KEYS: Partial<Record<ResourcePhase, string>> = {
  [ResourcePhase.IN_PROGRESS]: "inProgress",
  [ResourcePhase.AVAILABLE]: "available",
  [ResourcePhase.STOPPED]: "stopped",
  [ResourcePhase.FAILED]: "failed",
  [ResourcePhase.DELETING]: "deleting",
};

function phaseKey(status: ResourceStatus | undefined): string {
  // A Job stuck on a reason only the user can fix is IN_PROGRESS on the wire but a failure to them.
  if (isBlocked(status)) return "failed";
  return PHASE_KEYS[status?.phase as ResourcePhase] ?? "unknown";
}

// Still being set up or running: what the list and detail poll until it settles.
export function isJobPending(job: Job): boolean {
  return isInFlight(job.status) && !isBlocked(job.status);
}

export function isRunActive(run: JobRun): boolean {
  return isInFlight(run.status);
}

export function JobStatusBadge({ job }: { job: Job }): React.ReactElement {
  const { t } = useTranslation();
  const title = statusDetail(job.status) || undefined;
  return (
    <StatusBadge tone={isBlocked(job.status) ? "destructive" : phaseTone(job.status)} title={title}>
      {t(`jobs.phase.${phaseKey(job.status)}`)}
    </StatusBadge>
  );
}

export function RunStatusBadge({ run }: { run: JobRun }): React.ReactElement {
  const { t } = useTranslation();
  const title = statusDetail(run.status) || undefined;
  return (
    <StatusBadge tone={phaseTone(run.status)} title={title}>
      {t(`jobs.runPhase.${phaseKey(run.status)}`)}
    </StatusBadge>
  );
}

/** The display name, or the unique name for a Job nobody named. */
export function jobTitle(job: Job): string {
  return job.settings?.displayName || job.name;
}
