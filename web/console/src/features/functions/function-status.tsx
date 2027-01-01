import { type Function as FunctionResource, ResourcePhase } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { StatusBadge, type StatusTone } from "@minerva/ui";
import React from "react";
import { isBlocked, isSettled } from "../../lib/resource-status";

export type FunctionState = "noVersion" | "pending" | "ready" | "notReady";

export const FUNCTION_STATES: readonly FunctionState[] = ["pending", "ready", "notReady", "noVersion"];

// A function is still provisioning while its status is in flight (ADR-0102,
// ADR-0136). The server reports a Function with no active version as STOPPED.
export function isProvisioning(fn: FunctionResource): boolean {
  return !isSettled(fn.status) && !isBlocked(fn.status);
}

export function functionState(fn: FunctionResource): FunctionState {
  // A pod that cannot start (CrashLoop, ImagePullFailed ...) will not recover by waiting.
  if (isBlocked(fn.status)) return "notReady";
  switch (fn.status?.phase) {
    case ResourcePhase.STOPPED:
      return "noVersion";
    case ResourcePhase.AVAILABLE:
      return "ready";
    case ResourcePhase.FAILED:
      return "notReady";
    default:
      return "pending";
  }
}

const TONES: Record<FunctionState, StatusTone> = {
  noVersion: "neutral",
  pending: "info",
  ready: "success",
  notReady: "warning",
};

export function FunctionStatusBadge({ fn }: { fn: FunctionResource }): React.ReactElement {
  const { t } = useTranslation();
  const state = functionState(fn);
  return <StatusBadge tone={TONES[state]}>{t(`functions.state.${state}`)}</StatusBadge>;
}

/**
 * What the owner should look at: triggers that are not running, and messages
 * dropped after their last delivery. A trigger the dispatcher has not reported
 * on yet is not a problem.
 */
export function useTriggerProblems(fn: FunctionResource): string[] {
  const { t } = useTranslation();
  const names = new Set((fn.settings?.triggers ?? []).map((trigger) => trigger.name));
  const problems: string[] = [];
  for (const status of fn.triggerStatuses ?? []) {
    if (!names.has(status.name)) continue;
    if (status.state !== "Running") {
      problems.push(
        status.message === ""
          ? t("functions.triggerProblem.state", { name: status.name, state: status.state })
          : t("functions.triggerProblem.stateWithMessage", {
              name: status.name,
              state: status.state,
              message: status.message,
            }),
      );
    }
    if (status.lastDroppedTime !== undefined) {
      const when = formatDateTime(Number(status.lastDroppedTime.seconds) * 1000, currentLocale());
      problems.push(t("functions.triggerProblem.dropped", { name: status.name, when }));
    }
  }
  return problems;
}
