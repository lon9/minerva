import { FunctionAuth } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Card, CardContent, CardHeader, CardTitle } from "@minerva/ui";
import React from "react";
import { HostnameLink } from "../../lib/hostname-link";
import { ManagedBy } from "../../lib/managed-by";
import { useFunctionContext } from "./function-context";
import { authShortKey } from "./function-model";
import { useTriggerProblems } from "./function-status";

function Fact({ label, children }: { label: string; children: React.ReactNode }): React.ReactElement {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 text-sm font-medium">{children}</dd>
    </div>
  );
}

export function FunctionOverview(): React.ReactElement {
  const { t } = useTranslation();
  const { fn } = useFunctionContext();
  const problems = useTriggerProblems(fn);
  const settings = fn.settings;
  const hasTriggers = (settings?.triggers ?? []).length > 0;

  return (
    <div className="grid gap-6">
      <Card>
        <CardContent className="pt-6">
          <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <Fact label={t("functions.overview.endpoint")}>
              {fn.hostname ? (
                <HostnameLink hostname={fn.hostname} />
              ) : (
                <span className="text-muted-foreground">{t("functions.overview.noEndpoint")}</span>
              )}
            </Fact>
            <Fact label={t("functions.overview.invocation")}>
              {t(authShortKey(settings?.invocationAuth ?? FunctionAuth.IAM))}
            </Fact>
            <Fact label={t("functions.overview.activeVersion")}>
              {fn.activeVersionRef || (
                <span className="text-muted-foreground">{t("functions.overview.noActiveVersion")}</span>
              )}
            </Fact>
            <Fact label={t("functions.overview.concurrency")}>{settings?.concurrency ?? 1}</Fact>
            <Fact label={t("functions.overview.timeout")}>
              {t("functions.overview.timeoutValue", { seconds: settings?.timeoutSeconds ?? 30 })}
            </Fact>
            <Fact label={t("functions.overview.scaling")}>
              {t("functions.overview.scalingValue", {
                min: settings?.scaling?.minInstances ?? 0,
                max: settings?.scaling?.maxInstances ?? 10,
              })}
            </Fact>
            <Fact label={t("common.managedBy")}>
              <ManagedBy labels={fn.labels} />
            </Fact>
          </dl>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("functions.overview.problems")}</CardTitle>
        </CardHeader>
        <CardContent>
          {problems.length > 0 ? (
            <ul className="grid gap-2 text-sm text-warning">
              {problems.map((problem) => (
                <li key={problem}>{problem}</li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">
              {hasTriggers ? t("functions.overview.noProblems") : t("functions.overview.noTriggers")}
            </p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("functions.overview.conditions")}</CardTitle>
        </CardHeader>
        <CardContent>
          {fn.conditions.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t("functions.overview.noConditions")}</p>
          ) : (
            <ul className="grid gap-2 text-sm">
              {fn.conditions.map((condition) => (
                <li key={condition.type}>
                  {`${condition.type}: ${condition.status}`}
                  {condition.reason ? ` (${condition.reason}${condition.message ? `: ${condition.message}` : ""})` : ""}
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
