import { type Release, ResourcePhase, RolloutType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import React from "react";

type StepState = "done" | "current" | "pending";

// Progress is derived from the Release's traffic percentage: steps below it are
// passed, the step equal to it is in flight. Only Active and RollingOut carry a
// meaningful position; other phases show the plan without status.
function stepState(release: Release, weight: number): StepState | undefined {
  if (release.status?.phase === ResourcePhase.AVAILABLE) return "done";
  if (!(release.status?.phase === ResourcePhase.IN_PROGRESS && release.status.reason === "RollingOut"))
    return undefined;
  if (weight < release.trafficPercentage) return "done";
  return weight === release.trafficPercentage ? "current" : "pending";
}

export function CanarySteps({ release }: { release: Release }): React.ReactElement | null {
  const { t } = useTranslation();
  const strategy = release.rolloutStrategy;
  if (strategy?.type !== RolloutType.CANARY || strategy.canarySteps.length === 0) return null;

  return (
    <div className="text-sm">
      <ol className="list-inside list-decimal">
        {strategy.canarySteps.map((step) => {
          const state = stepState(release, step.weight);
          return (
            <li key={step.weight}>
              {state
                ? t("releases.canary.step", { weight: step.weight, state: t(`releases.canary.state.${state}`) })
                : `${step.weight}%`}
            </li>
          );
        })}
      </ol>
      {strategy.analysis?.enabled && <p>{t("releases.canary.analysis", { profile: strategy.analysis.profile })}</p>}
    </div>
  );
}
