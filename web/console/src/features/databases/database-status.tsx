import type { Database } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { StatusBadge } from "@minerva/ui";
import React from "react";
import { isFailed, phaseTone } from "../../lib/resource-status";
import { phaseKey } from "./model";

export function DatabaseStatusBadge({ db }: { db: Database }): React.ReactElement {
  const { t } = useTranslation();
  const phase = db.status?.phase;
  return <StatusBadge tone={phaseTone(db.status)}>{t(phaseKey(phase, db.status?.reason))}</StatusBadge>;
}

/** The colour of statusProblem: a failure is not a warning. */
export function problemClassName(db: Database): string {
  return isFailed(db.status) ? "text-destructive" : "text-warning";
}

/** Why the Database is not healthy, as "reason: message"; empty when nothing is reported. */
export function statusProblem(db: Database): string {
  const reason = db.status?.reason ?? "";
  const message = db.status?.message ?? "";
  if (reason === "") return message;
  return message === "" ? reason : `${reason}: ${message}`;
}
