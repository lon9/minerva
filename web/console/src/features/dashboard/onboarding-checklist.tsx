import { useTranslation } from "@minerva/i18n";
import { buttonVariants, Card, CardContent, CardHeader, CardTitle } from "@minerva/ui";
import React from "react";
import { Link } from "react-router-dom";
import type { OnboardingStep, OnboardingStepId } from "./dashboard-model";

interface OnboardingChecklistProps {
  steps: readonly OnboardingStep[];
  /** Where each step is done; every step has a destination even before an Environment exists. */
  paths: Record<OnboardingStepId, string>;
}

/** The first-deploy path. Shown only while a step is open; done steps stay visible so progress reads at a glance. */
export function OnboardingChecklist({ steps, paths }: OnboardingChecklistProps): React.ReactElement {
  const { t } = useTranslation();
  const nextStepId = steps.find((step) => !step.done)?.id;
  return (
    <Card className="mb-6">
      <CardHeader>
        <CardTitle>{t("projectDashboard.onboarding.title")}</CardTitle>
      </CardHeader>
      <CardContent>
        <ol aria-label={t("projectDashboard.onboarding.title")} className="grid gap-2">
          {steps.map((step) => (
            <li key={step.id} className="flex items-center gap-3 text-sm">
              <span
                aria-hidden
                className={
                  step.done
                    ? "flex h-5 w-5 items-center justify-center rounded-full bg-success-muted text-xs text-success"
                    : "h-5 w-5 rounded-full border border-border"
                }
              >
                {step.done ? "✓" : ""}
              </span>
              {step.done ? (
                <span className="text-muted-foreground line-through">
                  {t(`projectDashboard.onboarding.${step.id}`)}
                  <span className="sr-only">{t("projectDashboard.onboarding.done")}</span>
                </span>
              ) : (
                <Link
                  to={paths[step.id]}
                  className={
                    step.id === nextStepId
                      ? buttonVariants({ size: "xs" })
                      : "font-medium underline-offset-4 hover:underline"
                  }
                >
                  {t(`projectDashboard.onboarding.${step.id}`)}
                </Link>
              )}
            </li>
          ))}
        </ol>
      </CardContent>
    </Card>
  );
}
