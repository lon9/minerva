import { ScalingMetric } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@minerva/ui";
import React from "react";
import { Link } from "react-router-dom";
import { HostnameLink } from "../../lib/hostname-link";
import { ManagedBy } from "../../lib/managed-by";
import { shortId } from "../../lib/short-id";
import { useApplicationContext } from "./application-context";
import { accessShortKey } from "./use-access-options";

function Fact({ label, children }: { label: string; children: React.ReactNode }): React.ReactElement {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 text-sm font-medium">{children}</dd>
    </div>
  );
}

export function ApplicationOverview(): React.ReactElement {
  const { t } = useTranslation();
  const { application } = useApplicationContext();
  const { scaling, autoBuild } = application;
  const hasScaling = scaling !== undefined && scaling.maxReplicas > 0;
  // The active Release is what the Application should run; the current one is what the
  // orchestrator has applied. They differ while a rollout is in progress (or stuck).
  const rollingOut =
    application.activeReleaseRef !== "" && application.activeReleaseRef !== application.currentReleaseRef;

  return (
    <div className="grid gap-6">
      <Card>
        <CardContent className="pt-6">
          <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <Fact label={t("applications.overview.endpoint")}>
              {application.hostname ? (
                <HostnameLink hostname={application.hostname} />
              ) : (
                <span className="text-muted-foreground">{t("applications.overview.noEndpoint")}</span>
              )}
            </Fact>
            <Fact label={t("applications.overview.release")}>
              {application.activeReleaseRef === "" ? (
                <span className="text-muted-foreground">{t("applications.overview.notDeployed")}</span>
              ) : (
                <>
                  <Link to="releases" className="font-mono text-primary hover:underline">
                    {shortId(application.activeReleaseRef)}
                  </Link>
                  {rollingOut && (
                    <span className="ml-2 text-muted-foreground">
                      {t(
                        application.suspended
                          ? "applications.overview.rollingOutSuspended"
                          : "applications.overview.rollingOut",
                      )}
                    </span>
                  )}
                </>
              )}
            </Fact>
            <Fact label={t("applications.overview.access")}>{t(accessShortKey(application.accessAuth))}</Fact>
            <Fact label={t("applications.overview.readyReplicas")}>{application.readyReplicas}</Fact>
            <Fact label={t("applications.overview.scaling")}>
              {hasScaling
                ? t("applications.overview.scalingValue", {
                    min: scaling.minReplicas,
                    max: scaling.maxReplicas,
                    metric: t(
                      scaling.metric === ScalingMetric.MEMORY
                        ? "applications.metric.memory"
                        : "applications.metric.cpu",
                    ),
                    target: scaling.targetUtilization,
                  })
                : t("applications.overview.scalingNone")}
            </Fact>
            <Fact label={t("applications.overview.gitPush")}>
              {autoBuild?.enabled
                ? t("applications.overview.gitPushOn", { url: autoBuild.url, branch: autoBuild.branch })
                : t("applications.overview.gitPushOff")}
            </Fact>
            <Fact label={t("common.managedBy")}>
              <ManagedBy labels={application.labels} />
            </Fact>
          </dl>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("applications.overview.conditions")}</CardTitle>
        </CardHeader>
        <CardContent>
          {application.conditions.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t("applications.overview.noConditions")}</p>
          ) : (
            <details>
              <summary className="cursor-pointer text-sm text-muted-foreground">
                {t("applications.overview.conditionsHint", { count: application.conditions.length })}
              </summary>
              <div className="mt-3 overflow-x-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("applications.overview.conditionColumns.type")}</TableHead>
                      <TableHead>{t("applications.overview.conditionColumns.status")}</TableHead>
                      <TableHead>{t("applications.overview.conditionColumns.reason")}</TableHead>
                      <TableHead>{t("applications.overview.conditionColumns.message")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {application.conditions.map((condition) => (
                      <TableRow key={condition.type}>
                        <TableCell className="font-medium">{condition.type}</TableCell>
                        <TableCell>{condition.status}</TableCell>
                        <TableCell>{condition.reason}</TableCell>
                        <TableCell className="break-words">{condition.message}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            </details>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
