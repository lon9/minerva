import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import { PageHeader } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { useParams } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { buildScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import {
  FailedBuildsCard,
  NeedsAttentionCard,
  ProjectLimitsCard,
  RecentAuditCard,
  ResourceHealthCard,
  type ResourceRow,
  UnreadNotificationsCard,
  UsageSummaryCard,
} from "./dashboard-cards";
import {
  attentionItems,
  type HealthTally,
  onboardingSteps,
  problemBreakdown,
  tallyApplications,
  tallyDatabases,
  tallyFunctions,
} from "./dashboard-model";
import { OnboardingChecklist } from "./onboarding-checklist";
import { type FanoutResult, useEnvironmentFanout } from "./use-environment-fanout";

/**
 * Environment-spanning overview built from the existing list RPCs, one call
 * per Environment (no BFF). Only the first page of each list is counted.
 */
export function ProjectDashboard({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const { org, project } = useParams();

  const environmentsQuery = useQuery({
    queryKey: ["environments", projectId],
    queryFn: async () => await apiClients.projectAdmin.listEnvironments({ projectId }),
    enabled: projectId !== "",
  });
  const environments = environmentsQuery.data?.environments ?? [];
  const fanoutBase = { projectId, environments };

  // OPT_IN services answer FailedPrecondition while off (ADR-0100): a settled answer, so the
  // dashboard leaves them out instead of reporting a load failure. The key is ServiceGate's,
  // so enabling a service on the Services page is picked up here. When the lookup itself
  // fails, assume enabled: the server still decides.
  const servicesQuery = useQuery({
    queryKey: ["enabled-services", projectId],
    queryFn: async () => await apiClients.projectAdmin.listEnabledServices({ projectId }),
    enabled: projectId !== "",
  });
  const serviceEnabled = (name: string): boolean =>
    servicesQuery.isError ||
    (servicesQuery.data?.enabledServices.some((service) => service.serviceName === name) ?? false);
  const servicesKnown = !servicesQuery.isPending;

  const applications = useEnvironmentFanout({
    ...fanoutBase,
    key: "applications",
    fetch: async (environmentId) => await apiClients.applicationAdmin.listApplications({ projectId, environmentId }),
    select: (response) => response.applications,
  });
  const functions = useEnvironmentFanout({
    ...fanoutBase,
    key: "functions",
    fetch: async (environmentId) => await apiClients.functionAdmin.listFunctions({ projectId, environmentId }),
    enabled: servicesKnown && serviceEnabled("function"),
    select: (response) => response.functions,
  });
  const databases = useEnvironmentFanout({
    ...fanoutBase,
    key: "databases",
    fetch: async (environmentId) => await apiClients.databaseAdmin.listDatabases({ projectId, environmentId }),
    enabled: servicesKnown && serviceEnabled("database"),
    select: (response) => response.databases,
  });
  const builds = useEnvironmentFanout({
    ...fanoutBase,
    key: "builds",
    fetch: async (environmentId) => await apiClients.buildAdmin.listBuilds({ projectId, environmentId }),
    select: (response) => response.builds,
  });

  if (environmentsQuery.isError) {
    return (
      <div className="p-8">
        <PageHeader title={t("projectDashboard.title")} description={t("projectDashboard.description")} />
        <LoadError
          title={t("projectDashboard.loadFailed")}
          error={environmentsQuery.error}
          onRetry={() => environmentsQuery.refetch()}
        />
      </div>
    );
  }

  // Until the Environments are known the fan-outs are empty, which must not read as "no resources".
  const awaitingEnvironments = environmentsQuery.isPending;
  const attention = attentionItems({
    applications: applications.items,
    functions: functions.items,
    databases: databases.items,
  });
  const row = <Item,>(
    id: ResourceRow["id"],
    kind: ResourceRow["kind"],
    fanout: FanoutResult<Item>,
    tally: (items: readonly Item[]) => HealthTally,
    notEnabled = false,
  ): ResourceRow => ({
    id,
    kind,
    tally: tally(fanout.items),
    problems: problemBreakdown(attention, kind),
    isPending: !notEnabled && (fanout.isPending || awaitingEnvironments || !servicesKnown),
    isError: fanout.isError,
    notEnabled,
    refetch: fanout.refetch,
  });
  const rows: ResourceRow[] = [
    row("applications", "application", applications, tallyApplications),
    row("functions", "function", functions, tallyFunctions, servicesKnown && !serviceEnabled("function")),
    row("databases", "database", databases, tallyDatabases, servicesKnown && !serviceEnabled("database")),
  ];

  const steps = onboardingSteps({
    environments: environments.length,
    applications: applications.items,
    builds: builds.items.length,
  });
  const onboardingReady =
    environmentsQuery.isSuccess &&
    !applications.isPending &&
    !builds.isPending &&
    !applications.isError &&
    !builds.isError;

  const firstEnvironment = environments[0];
  const environmentsPage = buildScopePaths({ org, project }).project("environments");
  const inFirstEnvironment = (sub: string): string =>
    firstEnvironment
      ? buildScopePaths({
          org,
          project,
          env: formatScopedParam(firstEnvironment.name, firstEnvironment.environmentId),
        }).environment(sub)
      : environmentsPage;

  return (
    <div className="p-8">
      <PageHeader title={t("projectDashboard.title")} description={t("projectDashboard.description")} />
      {onboardingReady && steps.some((step) => !step.done) && (
        <OnboardingChecklist
          steps={steps}
          paths={{
            environment: environmentsPage,
            application: inFirstEnvironment("applications?create=1"),
            build: inFirstEnvironment("builds"),
            release: inFirstEnvironment("releases"),
          }}
        />
      )}
      <div className="grid min-w-0 gap-6 lg:grid-cols-2 [&>*]:min-w-0">
        <NeedsAttentionCard
          items={attention}
          environments={environments}
          isPending={
            awaitingEnvironments ||
            !servicesKnown ||
            applications.isPending ||
            functions.isPending ||
            databases.isPending
          }
          isError={applications.isError || functions.isError || databases.isError}
          onRetry={() => {
            applications.refetch();
            functions.refetch();
            databases.refetch();
          }}
        />
        <ResourceHealthCard rows={rows} environments={environments} />
        <FailedBuildsCard
          builds={{ ...builds, isPending: builds.isPending || awaitingEnvironments }}
          environments={environments}
        />
        <UsageSummaryCard apiClients={apiClients} />
        <ProjectLimitsCard apiClients={apiClients} />
        <RecentAuditCard apiClients={apiClients} />
        <UnreadNotificationsCard apiClients={apiClients} />
      </div>
    </div>
  );
}
