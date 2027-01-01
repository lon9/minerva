import { type Release, ResourcePhase } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { StatusBadge } from "@minerva/ui";
import React from "react";
import { isFailed, isInFlight, phaseTone, statusDetail } from "../../lib/resource-status";

// Label keys by the reason the server reports (ADR-0136). AwaitingPromotion is
// the Release nobody has promoted yet; Superseded is a retired one.
const REASON_KEYS: Record<string, string> = {
  AwaitingPromotion: "pending",
  RollingOut: "rollingOut",
  Active: "active",
  Superseded: "superseded",
};

export function isReleaseInFlight(release: Release): boolean {
  return isInFlight(release.status);
}

export function isAwaitingPromotion(release: Release): boolean {
  return release.status?.phase === ResourcePhase.IN_PROGRESS && release.status.reason === "AwaitingPromotion";
}

export function isSuperseded(release: Release): boolean {
  return release.status?.phase === ResourcePhase.STOPPED && release.status.reason === "Superseded";
}

/** Every key releasePhaseKey can return, in the order a filter lists them. */
export const RELEASE_PHASE_KEYS = ["pending", "rollingOut", "active", "superseded", "failed", "unknown"] as const;

/** The label key (under releases.phase) of a Release's state. */
export function releasePhaseKey(release: Release): string {
  return isFailed(release.status) ? "failed" : (REASON_KEYS[release.status?.reason ?? ""] ?? "unknown");
}

export function ReleasePhaseBadge({ release }: { release: Release }): React.ReactElement {
  const { t } = useTranslation();
  const key = releasePhaseKey(release);
  return <StatusBadge tone={phaseTone(release.status)}>{t(`releases.phase.${key}`)}</StatusBadge>;
}

// failureReason explains a failed Release from its status (e.g. NonRootRequired,
// QuotaExceeded), so it needs no separate view.
export function failureReason(release: Release): string {
  if (isFailed(release.status)) return statusDetail(release.status);
  const failed = release.conditions.find((c) => c.status === "False");
  if (!failed) return "";
  return failed.message ? `${failed.reason}: ${failed.message}` : failed.reason;
}
