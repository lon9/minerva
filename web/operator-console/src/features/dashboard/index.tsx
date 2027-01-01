import { Code, ConnectError } from "@connectrpc/connect";
import { ProjectState } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { DashboardCard } from "@minerva/shell";
import { PageHeader, StatusBadge } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Link } from "react-router-dom";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { getRuntimeConfig } from "../../lib/runtime-config";
import { QUEUE_QUERY_KEY } from "../access-requests/query-keys";
import { summarizeClusters } from "../clusters/model";
import { CLUSTERS_QUERY_KEY } from "../clusters/query-keys";
import { IDENTITY_PROVIDERS_QUERY_KEY } from "../identity-providers/query-keys";
import { totalOrphans } from "../orphaned-resources/model";
import { ORPHANED_RESOURCES_QUERY_KEY } from "../orphaned-resources/query-keys";
import { PROJECT_DELETIONS_QUERY_KEY } from "../project-deletions/query-keys";
import { TRUSTED_SYSTEM_SERVICES_QUERY_KEY } from "../trusted-system-services/query-keys";
import { countPendingAccessRequests, summarizeIdentityProviders, summarizeProjectDeletions } from "./dashboard-model";

// Enough to see a backlog at a glance; the deletions page paginates the rest.
const DELETION_SAMPLE_SIZE = 50;

const MONITORING_LINKS = [
  { labelKey: "operatorDashboard.linkGrafana", configKey: "grafanaUrl" },
  { labelKey: "operatorDashboard.linkAlertmanager", configKey: "alertmanagerUrl" },
  { labelKey: "operatorDashboard.linkRunbook", configKey: "runbookUrl" },
] as const;

// Only http(s) URLs become links: the value comes from deployment config, but an
// href is a script sink, so anything else (javascript:, data:) is dropped.
function monitoringLinksFromConfig(): Array<{ labelKey: (typeof MONITORING_LINKS)[number]["labelKey"]; href: string }> {
  const config = getRuntimeConfig();
  return MONITORING_LINKS.flatMap(({ labelKey, configKey }) => {
    const href = config[configKey];
    return href && /^https?:\/\//i.test(href) ? [{ labelKey, href }] : [];
  });
}

function Figure({ value, label }: { value: number; label: string }): React.ReactElement {
  return (
    <div className="flex items-baseline gap-3">
      <span className="text-3xl font-semibold tabular-nums">{value}</span>
      <span className="text-sm text-muted-foreground">{label}</span>
    </div>
  );
}

/**
 * Operator landing page built from the existing platform list RPCs (no BFF).
 * Each card loads, fails and retries on its own, so one unavailable service
 * never blanks the others or reads as "nothing to do".
 */
function groupAlertsByName(alerts: readonly { name: string }[]): { name: string; count: number }[] {
  const counts = new Map<string, number>();
  for (const { name } of alerts) counts.set(name, (counts.get(name) ?? 0) + 1);
  return [...counts].map(([name, count]) => ({ name, count }));
}

export default function OperatorDashboardFeature(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);

  const accessRequests = useQuery({
    queryKey: QUEUE_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listAccessRequests({}),
  });
  const deletions = useQuery({
    queryKey: [...PROJECT_DELETIONS_QUERY_KEY, "dashboard"],
    queryFn: () =>
      apiClients.projectPlatformAdmin.listProjectDeletions({
        stateFilter: [ProjectState.DELETE_REQUESTED, ProjectState.DELETING],
        pageSize: DELETION_SAMPLE_SIZE,
        pageToken: "",
      }),
  });
  const orphans = useQuery({
    queryKey: ORPHANED_RESOURCES_QUERY_KEY,
    queryFn: () => apiClients.applicationPlatformAdmin.listOrphanedResources({}),
    refetchOnWindowFocus: false,
  });
  const trustedServices = useQuery({
    queryKey: TRUSTED_SYSTEM_SERVICES_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listTrustedSystemServices({}),
  });
  const providers = useQuery({
    queryKey: IDENTITY_PROVIDERS_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listIdentityProviders({}),
  });

  const clusters = useQuery({
    queryKey: CLUSTERS_QUERY_KEY,
    queryFn: () => apiClients.projectPlatformAdmin.listClusters({}),
  });

  const alerts = useQuery({
    queryKey: ["operator", "firing-alerts"],
    queryFn: () => apiClients.projectPlatformAdmin.listFiringAlerts({}),
    // Unimplemented means no Alertmanager is configured; retrying cannot change that.
    retry: false,
  });
  const alertsNotConfigured = alerts.error instanceof ConnectError && alerts.error.code === Code.Unimplemented;

  const clusterSummary = summarizeClusters(clusters.data?.clusters ?? []);
  const monitoringLinks = monitoringLinksFromConfig();
  const deletionSummary = summarizeProjectDeletions(deletions.data?.deletions ?? []);
  const providerSummary = summarizeIdentityProviders(providers.data?.providers ?? []);
  const orphanTotal = totalOrphans(orphans.data?.counts ?? []);
  const unreachableClusterIds = orphans.data?.unreachableClusterIds ?? [];

  return (
    <div className="p-8">
      <PageHeader title={t("operatorDashboard.title")} description={t("operatorDashboard.description")} />
      <div className="grid gap-6 lg:grid-cols-2">
        <DashboardCard
          title={t("operatorDashboard.accessRequests")}
          isPending={accessRequests.isPending}
          isError={accessRequests.isError}
          onRetry={() => void accessRequests.refetch()}
          to="/access-requests"
          toLabel={t("operatorDashboard.viewAll")}
        >
          <Figure
            value={countPendingAccessRequests(accessRequests.data?.accessRequests ?? [])}
            label={t("operatorDashboard.pendingRequests")}
          />
        </DashboardCard>

        <DashboardCard
          title={t("operatorDashboard.projectDeletions")}
          isPending={deletions.isPending}
          isError={deletions.isError}
          onRetry={() => void deletions.refetch()}
          to="/project-deletions"
          toLabel={t("operatorDashboard.viewAll")}
        >
          <div className="flex flex-wrap gap-2">
            <StatusBadge tone="info">
              {t("operatorDashboard.graceActive", { count: deletionSummary.graceActive })}
            </StatusBadge>
            <StatusBadge tone="neutral">
              {t("operatorDashboard.cascading", { count: deletionSummary.cascading })}
            </StatusBadge>
            {deletionSummary.failed > 0 && (
              <StatusBadge tone="destructive">
                {t("operatorDashboard.failedCascades", { count: deletionSummary.failed })}
              </StatusBadge>
            )}
          </div>
        </DashboardCard>

        <DashboardCard
          title={t("operatorDashboard.clusters")}
          isPending={clusters.isPending}
          isError={clusters.isError}
          error={clusters.error}
          onRetry={() => void clusters.refetch()}
          to="/clusters"
          toLabel={t("operatorDashboard.viewAll")}
        >
          <div className="flex flex-wrap gap-2">
            <StatusBadge tone="neutral">
              {t("operatorDashboard.clustersTotal", { count: clusterSummary.total })}
            </StatusBadge>
            {clusterSummary.nearFull > 0 && (
              <StatusBadge tone="warning">
                {t("operatorDashboard.clustersNearlyFull", { count: clusterSummary.nearFull })}
              </StatusBadge>
            )}
            {clusterSummary.draining > 0 && (
              <StatusBadge tone="warning">
                {t("operatorDashboard.clustersDraining", { count: clusterSummary.draining })}
              </StatusBadge>
            )}
          </div>
        </DashboardCard>

        <DashboardCard
          title={t("operatorDashboard.monitoring")}
          isPending={false}
          isError={false}
          onRetry={() => undefined}
        >
          <div className="mb-3 text-sm">
            {alerts.isPending ? null : alertsNotConfigured ? (
              <p className="text-muted-foreground">{t("operatorDashboard.alertsNotConfigured")}</p>
            ) : alerts.isError ? (
              <p role="alert" className="text-destructive">
                {t("operatorDashboard.alertsError")}{" "}
                <button type="button" className="underline" onClick={() => void alerts.refetch()}>
                  {t("operatorDashboard.retry")}
                </button>
              </p>
            ) : alerts.data.alerts.length === 0 ? (
              <StatusBadge tone="success">{t("operatorDashboard.alertsNone")}</StatusBadge>
            ) : (
              <>
                <StatusBadge tone="destructive">
                  {t("operatorDashboard.alertsFiring", { count: alerts.data.alerts.length })}
                </StatusBadge>
                <ul className="mt-2 space-y-1">
                  {groupAlertsByName(alerts.data.alerts).map(({ name, count }) => (
                    <li key={name} className="font-mono text-xs">
                      {count > 1 ? `${name} ×${count}` : name}
                    </li>
                  ))}
                </ul>
              </>
            )}
          </div>
          {monitoringLinks.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t("operatorDashboard.monitoringNotConfigured")}</p>
          ) : (
            <>
              <p className="mb-2 text-sm text-muted-foreground">{t("operatorDashboard.monitoringDescription")}</p>
              <ul className="space-y-2 text-sm">
                {monitoringLinks.map((link) => (
                  <li key={link.labelKey}>
                    <a href={link.href} target="_blank" rel="noreferrer" className="hover:underline">
                      {t(link.labelKey)}
                    </a>
                  </li>
                ))}
              </ul>
            </>
          )}
        </DashboardCard>

        <DashboardCard
          title={t("operatorDashboard.orphanedResources")}
          isPending={orphans.isPending}
          isError={orphans.isError}
          onRetry={() => void orphans.refetch()}
          to="/orphaned-resources"
          toLabel={t("operatorDashboard.viewAll")}
        >
          <Figure value={orphanTotal} label={t("operatorDashboard.orphans", { count: orphanTotal })} />
          {unreachableClusterIds.length > 0 && (
            <div className="mt-2">
              {/* Lists every unreachable cluster, so it has to wrap on narrow screens. */}
              <StatusBadge
                tone="warning"
                className="whitespace-normal [overflow-wrap:anywhere] [&>[aria-hidden]]:shrink-0"
              >
                {t("operatorDashboard.orphansNotChecked", { clusters: unreachableClusterIds.join(", ") })}
              </StatusBadge>
            </div>
          )}
        </DashboardCard>

        <DashboardCard
          title={t("operatorDashboard.platformSettings")}
          isPending={trustedServices.isPending || providers.isPending}
          isError={trustedServices.isError || providers.isError}
          onRetry={() => {
            void trustedServices.refetch();
            void providers.refetch();
          }}
        >
          <ul className="space-y-2 text-sm">
            <li>
              <Link to="/trusted-system-services" className="hover:underline">
                {t("operatorDashboard.trustedServices", {
                  count: trustedServices.data?.trustedSystemServices.length ?? 0,
                })}
              </Link>
            </li>
            <li className="flex flex-wrap items-center gap-2">
              <Link to="/identity-providers" className="hover:underline">
                {t("operatorDashboard.identityProviders")}
              </Link>
              <StatusBadge tone="success">
                {t("operatorDashboard.providersEnabled", { count: providerSummary.enabled })}
              </StatusBadge>
              {providerSummary.disabled > 0 && (
                <StatusBadge tone="neutral">
                  {t("operatorDashboard.providersDisabled", { count: providerSummary.disabled })}
                </StatusBadge>
              )}
            </li>
          </ul>
        </DashboardCard>
      </div>
    </div>
  );
}
