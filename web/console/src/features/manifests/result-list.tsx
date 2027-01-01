import { useTranslation } from "@minerva/i18n";
import React from "react";
import { STATUS_KEYS } from "./model";
import type { ApplyRun } from "./use-apply-run";

/** The outcome of each resource as it arrives, and what to do next. */
export function ResultList({ run }: { run: ApplyRun }): React.ReactElement | null {
  const { t } = useTranslation();
  if (!run.running && !run.converged && run.problem === "" && run.results.length === 0) return null;

  return (
    <div className="grid gap-2">
      <h2 className="font-medium">{t("manifests.results")}</h2>
      {run.running && <p role="status">{t("manifests.applying")}</p>}
      <ul className="grid gap-1 text-sm">
        {run.results.map((r) => (
          <li key={`${r.kind}/${r.environment}/${r.name}`} className="flex flex-wrap gap-2">
            <span className="font-medium">{t(STATUS_KEYS[r.status] ?? "manifests.status.failed")}</span>
            <span>
              {r.kind}/{r.name}
            </span>
            {r.message && <span className="text-muted-foreground">{r.message}</span>}
          </li>
        ))}
      </ul>
      {run.converged && <p role="status">{t("manifests.applied")}</p>}
      {!run.running && !run.converged && (
        <div role="alert" className="grid gap-1 text-destructive">
          {run.problem && <p>{run.problem}</p>}
          <p>{t("manifests.planAgain")}</p>
        </div>
      )}
    </div>
  );
}
