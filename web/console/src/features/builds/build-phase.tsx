import type { Build } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { StatusBadge } from "@minerva/ui";
import React from "react";
import { isFailed, isInFlight, phaseTone, statusDetail } from "../../lib/resource-status";

// Label keys by the reason the server reports for a Build that is not failed
// (ADR-0136); a failed Build always reads "failed" and shows its reason beside it.
const REASON_KEYS: Record<string, string> = {
  Pending: "pending",
  Running: "running",
  Succeeded: "succeeded",
  Cancelled: "cancelled",
};

export function isBuildInFlight(build: Build): boolean {
  return isInFlight(build.status);
}

// A running Build's log can be followed from its Pod; a pending one has no Pod yet.
export function isBuildRunning(build: Build): boolean {
  return isInFlight(build.status) && build.status?.reason === "Running";
}

export function BuildPhaseBadge({ build }: { build: Build }): React.ReactElement {
  const { t } = useTranslation();
  const key = isFailed(build.status) ? "failed" : (REASON_KEYS[build.status?.reason ?? ""] ?? "unknown");
  return <StatusBadge tone={phaseTone(build.status)}>{t(`builds.phase.${key}`)}</StatusBadge>;
}

// failureReason explains a failed Build from its status, or a Build that is
// still waiting (e.g. QuotaExceeded from ADR-0083) from its first False
// condition, without a separate log view.
export function failureReason(build: Build): string {
  if (isFailed(build.status)) return statusDetail(build.status);
  // A cancelled Build is the user's own act; its condition needs no explaining.
  if (build.status?.reason === "Cancelled") return "";
  const failed = build.conditions.find((c) => c.status === "False");
  if (!failed) return "";
  return failed.message ? `${failed.reason}: ${failed.message}` : failed.reason;
}
