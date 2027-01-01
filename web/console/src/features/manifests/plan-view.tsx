import type { PlanManifestResponse } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import React from "react";
import { ACTION_KEYS, hasReplacement } from "./model";

const CELL = "border border-input p-2 text-left align-top";

/** What applying the reviewed manifest would do. */
export function PlanView({ plan }: { plan: PlanManifestResponse }): React.ReactElement {
  const { t } = useTranslation();

  return (
    <div className="grid gap-2">
      <h2 className="font-medium">{t("manifests.changes")}</h2>
      {!plan.hasChanges && <p role="status">{t("manifests.nothing")}</p>}
      {hasReplacement(plan) && <p className="text-destructive">{t("manifests.replaceBlocked")}</p>}
      <div className="overflow-x-auto">
        <table className="w-full border-collapse border border-input">
          <thead className="bg-muted">
            <tr>
              <th className={CELL}>{t("manifests.change")}</th>
              <th className={CELL}>{t("manifests.kind")}</th>
              <th className={CELL}>{t("manifests.name")}</th>
              <th className={CELL}>{t("manifests.environment")}</th>
              <th className={CELL}>{t("manifests.details")}</th>
            </tr>
          </thead>
          <tbody>
            {plan.entries.map((e) => (
              <tr key={`${e.kind}/${e.environment}/${e.name}`}>
                <td className={CELL}>{t(ACTION_KEYS[e.action] ?? "manifests.action.unchanged")}</td>
                <td className={CELL}>{e.kind}</td>
                <td className={CELL}>{e.name}</td>
                <td className={CELL}>{e.environment}</td>
                <td className={CELL}>
                  {[...e.immutablePaths, ...e.changedPaths].join(", ")}
                  {e.releaseTo && <div className="break-all">{t("manifests.release", { image: e.releaseTo })}</div>}
                  {e.warnings.map((w) => (
                    <div key={w} className="text-warning">
                      {w}
                    </div>
                  ))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
