import { type Application, ResourcePhase } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { StatusBadge, type StatusTone } from "@minerva/ui";
import React from "react";
import { isBlocked, isSettled } from "../../lib/resource-status";

export type ApplicationState = "running" | "suspended" | "provisioning" | "notDeployed" | "failed";

export const APPLICATION_STATES: readonly ApplicationState[] = [
  "running",
  "provisioning",
  "failed",
  "notDeployed",
  "suspended",
];

// Reason the server reports on a STOPPED Application nobody has deployed yet
// (services/orchestrator reasonNoActiveRelease): nothing is rolling out, so it
// is neither provisioning nor failed.
const REASON_NO_ACTIVE_RELEASE = "NoActiveRelease";

// The server derives status from the Application's conditions (ADR-0136), so
// every state below reads status only. A rollout stuck on a reason only the
// user can fix (CrashLoop, NonRootRequired, ...) is IN_PROGRESS on the wire but
// is a failure to the user, as it is for `--wait` in the CLI.
export function isFailed(app: Application): boolean {
  return app.status?.phase === ResourcePhase.FAILED || isBlocked(app.status);
}

// Still moving (rolling out) or failed: what the AI failure analysis is offered for.
export function isNotReady(app: Application): boolean {
  return app.status?.phase === ResourcePhase.IN_PROGRESS || isFailed(app);
}

export function isNotDeployed(app: Application): boolean {
  return app.status?.phase === ResourcePhase.STOPPED && app.status.reason === REASON_NO_ACTIVE_RELEASE;
}

// Provisioning while the status is in flight; suspended, failed and
// not-deployed Applications are settled, so polling stops.
export function isProvisioning(app: Application): boolean {
  return !isSettled(app.status) && !isBlocked(app.status);
}

export function applicationState(app: Application): ApplicationState {
  if (isNotDeployed(app)) return "notDeployed";
  if (isBlocked(app.status)) return "failed";
  switch (app.status?.phase) {
    case ResourcePhase.STOPPED:
      return "suspended";
    case ResourcePhase.FAILED:
      return "failed";
    case ResourcePhase.AVAILABLE:
      return "running";
    default:
      return "provisioning";
  }
}

/** The reason and message behind a failed Application, or undefined when it has not failed. */
export function applicationFailure(app: Application): { reason: string; message: string } | undefined {
  if (!isFailed(app)) return undefined;
  return { reason: app.status?.reason ?? "", message: app.status?.message ?? "" };
}

const TONES: Record<ApplicationState, StatusTone> = {
  running: "success",
  suspended: "neutral",
  provisioning: "info",
  notDeployed: "neutral",
  failed: "destructive",
};

export function ApplicationStatusBadge({ application }: { application: Application }): React.ReactElement {
  const { t } = useTranslation();
  const state = applicationState(application);
  const failure = applicationFailure(application);
  const title =
    failure === undefined ? undefined : [failure.reason, failure.message].filter((s) => s !== "").join(": ");
  return (
    <StatusBadge tone={TONES[state]} title={title}>
      {t(`applications.state.${state}`)}
    </StatusBadge>
  );
}
