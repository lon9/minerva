import { type ApiClients, type Build, type Environment, GroupBy } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { DashboardCard, OUTCOME_LABEL_KEYS, OUTCOME_TONES } from "@minerva/shell";
import { Button, StatusBadge } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Link, useParams } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { buildScopePaths, useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { BuildPhaseBadge, failureReason } from "../builds/build-phase";
import { buildMeterCharts, periodStarts, usageRange } from "../usage/model";
import { ProjectLimitsList, useProjectLimits } from "../usage/project-limits";
import { formatAmount, useMeterLabel } from "../usage/usage-chart";
import {
  type AttentionItem,
  type EnvironmentProblemCount,
  type HealthTally,
  recentFailedBuilds,
} from "./dashboard-model";
import type { FanoutResult } from "./use-environment-fanout";

const MILLIS_PER_SECOND = 1000;
const FAILED_BUILD_LIMIT = 5;
const AUDIT_EVENT_LIMIT = 5;
const ATTENTION_LIMIT = 8;

const ATTENTION_SEGMENT: Record<AttentionItem["kind"], string> = {
  application: "applications",
  function: "functions",
  database: "databases",
};

// The list screens' status facet value that selects the problem state of each kind.
const PROBLEM_FACET_VALUE: Record<AttentionItem["kind"], string> = {
  application: "failed",
  function: "notReady",
  database: "failed",
};

export interface ResourceRow {
  id: "applications" | "functions" | "databases";
  kind: AttentionItem["kind"];
  tally: HealthTally;
  /** Problem resources per Environment; each entry links to that Environment's filtered list. */
  problems: readonly EnvironmentProblemCount[];
  isPending: boolean;
  isError: boolean;
  /** The service is not enabled for the Project (ADR-0100): nothing to count, nothing to retry. */
  notEnabled: boolean;
  refetch: () => void;
}

// The words of each kind's list screen for the states that are not serving. A Function is never
// suspended here and a Database is never "not deployed", so those keys are not reached.
const SUSPENDED_KEY: Record<AttentionItem["kind"], string> = {
  application: "projectDashboard.suspended",
  function: "projectDashboard.suspended",
  database: "projectDashboard.stopped",
};
const NOT_DEPLOYED_KEY: Record<AttentionItem["kind"], string> = {
  application: "projectDashboard.notDeployed",
  function: "projectDashboard.noActiveVersion",
  database: "projectDashboard.notDeployed",
};

function TallyBadges({ kind, tally }: { kind: AttentionItem["kind"]; tally: HealthTally }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <span className="flex flex-wrap gap-1.5">
      {tally.ready > 0 && (
        <StatusBadge tone="success">{t("projectDashboard.running", { count: tally.ready })}</StatusBadge>
      )}
      {tally.inProgress > 0 && (
        <StatusBadge tone="info">{t("projectDashboard.inProgress", { count: tally.inProgress })}</StatusBadge>
      )}
      {tally.problem > 0 && (
        <StatusBadge tone="destructive">{t("projectDashboard.problem", { count: tally.problem })}</StatusBadge>
      )}
      {tally.suspended > 0 && (
        <StatusBadge tone="neutral">{t(SUSPENDED_KEY[kind], { count: tally.suspended })}</StatusBadge>
      )}
      {tally.notDeployed > 0 && (
        <StatusBadge tone="neutral">{t(NOT_DEPLOYED_KEY[kind], { count: tally.notDeployed })}</StatusBadge>
      )}
    </span>
  );
}

/** One link per Environment holding problem resources, to that Environment's list filtered to the problem state. */
function ProblemLinks({
  row,
  environments,
  scope,
}: {
  row: ResourceRow;
  environments: readonly Environment[];
  scope: { org?: string; project?: string };
}): React.ReactElement {
  const { t } = useTranslation();
  return (
    <ul
      aria-label={t("projectDashboard.problemsByEnvironment")}
      className="flex w-full flex-wrap gap-x-4 gap-y-1 text-sm"
    >
      {row.problems.map(({ environmentId, count }) => {
        const environment = environments.find((candidate) => candidate.environmentId === environmentId);
        if (!environment) return null;
        const env = formatScopedParam(environment.name, environment.environmentId);
        const path = buildScopePaths({ ...scope, env }).environment(ATTENTION_SEGMENT[row.kind]);
        return (
          <li key={environmentId}>
            <Link
              to={`${path}?f.status=${PROBLEM_FACET_VALUE[row.kind]}`}
              className="text-destructive underline-offset-4 hover:underline"
            >
              {environment.name}: {count}
            </Link>
          </li>
        );
      })}
    </ul>
  );
}

/** Counts per resource kind; each row fails and retries on its own so one disabled service hides nothing else. */
export function ResourceHealthCard({
  rows,
  environments,
}: {
  rows: readonly ResourceRow[];
  environments: readonly Environment[];
}): React.ReactElement {
  const { t } = useTranslation();
  const { org, project } = useParams();
  return (
    <DashboardCard title={t("projectDashboard.resources")} isPending={false} isError={false} onRetry={() => undefined}>
      <ul className="divide-y divide-border">
        {rows.map((row) => (
          <li
            key={row.id}
            aria-label={t(`projectDashboard.${row.id}`)}
            className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3"
          >
            <span className="text-sm font-medium">{t(`projectDashboard.${row.id}`)}</span>
            {row.notEnabled ? (
              <span className="text-sm text-muted-foreground">{t("projectDashboard.notEnabled")}</span>
            ) : row.isError ? (
              <Button variant="outline" size="sm" onClick={row.refetch}>
                {t("errors.retry")}
              </Button>
            ) : row.isPending ? (
              <span className="text-sm text-muted-foreground">{t("common.loading")}</span>
            ) : row.tally.total === 0 ? (
              <span className="text-sm text-muted-foreground">{t("projectDashboard.none")}</span>
            ) : (
              <span className="flex min-w-0 flex-wrap items-center gap-3">
                <span className="text-2xl font-semibold tabular-nums">{row.tally.total}</span>
                <TallyBadges kind={row.kind} tally={row.tally} />
              </span>
            )}
            {!row.isError && !row.isPending && row.problems.length > 0 && (
              <ProblemLinks row={row} environments={environments} scope={{ org, project }} />
            )}
          </li>
        ))}
      </ul>
    </DashboardCard>
  );
}

/** Failed or not-ready resources from the already-loaded lists, each linking to its detail page. */
export function NeedsAttentionCard({
  items,
  environments,
  isPending,
  isError,
  onRetry,
}: {
  items: readonly AttentionItem[];
  environments: readonly Environment[];
  isPending: boolean;
  isError: boolean;
  onRetry: () => void;
}): React.ReactElement {
  const { t } = useTranslation();
  const { org, project } = useParams();
  const shown = items.slice(0, ATTENTION_LIMIT);
  const hidden = items.length - shown.length;

  return (
    <DashboardCard
      title={t("projectDashboard.needsAttention")}
      isPending={isPending}
      isError={isError}
      onRetry={onRetry}
    >
      {shown.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("projectDashboard.needsAttentionEmpty")}</p>
      ) : (
        <ul className="divide-y divide-border">
          {shown.map((item) => {
            const environment = environments.find((candidate) => candidate.environmentId === item.environmentId);
            const env = environment ? formatScopedParam(environment.name, environment.environmentId) : undefined;
            const to = buildScopePaths({ org, project, env }).environment(
              `${ATTENTION_SEGMENT[item.kind]}/${formatScopedParam(item.name, item.id)}`,
            );
            return (
              <li
                key={`${item.kind}-${item.id}`}
                className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2 text-sm"
              >
                <span className="flex min-w-0 flex-col">
                  <Link to={to} className="truncate font-medium underline-offset-4 hover:underline">
                    {item.name}
                  </Link>
                  {environment && (
                    <span className="text-xs text-muted-foreground">
                      {t("projectDashboard.needsAttentionIn", { environment: environment.name })}
                    </span>
                  )}
                </span>
                {item.reason !== "" && <span className="min-w-0 truncate text-muted-foreground">{item.reason}</span>}
              </li>
            );
          })}
        </ul>
      )}
      {hidden > 0 && <p className="pt-2 text-xs text-muted-foreground">+{hidden}</p>}
    </DashboardCard>
  );
}

export function FailedBuildsCard({
  builds,
  environments,
}: {
  builds: FanoutResult<Build>;
  environments: readonly Environment[];
}): React.ReactElement {
  const { t } = useTranslation();
  const { org, project } = useParams();
  const failed = recentFailedBuilds(builds.items, FAILED_BUILD_LIMIT);

  const buildsPath = (environmentId: string): string => {
    const environment = environments.find((candidate) => candidate.environmentId === environmentId);
    const env = environment ? formatScopedParam(environment.name, environment.environmentId) : undefined;
    return buildScopePaths({ org, project, env }).environment("builds");
  };

  return (
    <DashboardCard
      title={t("projectDashboard.failedBuilds")}
      isPending={builds.isPending}
      isError={builds.isError}
      onRetry={builds.refetch}
    >
      {failed.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("projectDashboard.noFailedBuilds")}</p>
      ) : (
        <ul className="divide-y divide-border">
          {failed.map((build) => (
            <li key={build.buildId} className="flex items-center justify-between gap-3 py-2 text-sm">
              <Link
                to={buildsPath(build.environmentId)}
                className="font-mono text-xs underline-offset-4 hover:underline"
              >
                {build.buildId}
              </Link>
              <span className="truncate text-muted-foreground">{failureReason(build)}</span>
              <BuildPhaseBadge build={build} />
            </li>
          ))}
        </ul>
      )}
    </DashboardCard>
  );
}

export function RecentAuditCard({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const query = useQuery({
    queryKey: ["dashboard-audit", projectId],
    queryFn: async () => await apiClients.audit.listAuditEvents({ projectId }),
  });
  const events = (query.data?.events ?? []).slice(0, AUDIT_EVENT_LIMIT);

  return (
    <DashboardCard
      title={t("projectDashboard.recentAudit")}
      isPending={query.isPending}
      isError={query.isError}
      onRetry={() => void query.refetch()}
      to={paths.project("audit")}
      toLabel={t("projectDashboard.viewAll")}
    >
      {events.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("projectDashboard.noAudit")}</p>
      ) : (
        <ul className="divide-y divide-border">
          {events.map((event) => (
            <li key={event.auditEventId} className="flex items-center justify-between gap-3 py-2 text-sm">
              <span className="font-mono text-xs">{event.action}</span>
              <span className="truncate text-muted-foreground">
                {event.occurTime
                  ? formatDateTime(Number(event.occurTime.seconds) * MILLIS_PER_SECOND, currentLocale())
                  : ""}
              </span>
              <StatusBadge tone={OUTCOME_TONES[event.outcome] ?? "neutral"}>
                {t(OUTCOME_LABEL_KEYS[event.outcome] ?? "audit.outcomeUnknown")}
              </StatusBadge>
            </li>
          ))}
        </ul>
      )}
    </DashboardCard>
  );
}

export function UsageSummaryCard({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const query = useQuery({
    queryKey: ["dashboard-usage", projectId],
    queryFn: async () => {
      const { granularity, startSeconds, endSeconds } = usageRange("7d", Math.floor(Date.now() / MILLIS_PER_SECOND));
      const response = await apiClients.metering.getProjectUsage({
        projectId,
        startTime: { seconds: BigInt(startSeconds) },
        endTime: { seconds: BigInt(endSeconds) },
        granularity,
        groupBy: GroupBy.SERVICE,
      });
      return buildMeterCharts(response.series, periodStarts(granularity, startSeconds, endSeconds));
    },
  });
  const charts = query.data ?? [];
  const meterLabel = useMeterLabel();

  return (
    <DashboardCard
      title={t("projectDashboard.usage")}
      isPending={query.isPending}
      isError={query.isError}
      onRetry={() => void query.refetch()}
      to={paths.project("usage")}
      toLabel={t("projectDashboard.viewAll")}
    >
      {charts.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("projectDashboard.noUsage")}</p>
      ) : (
        <dl className="grid gap-3">
          {charts.map((chart) => (
            <div key={chart.meter} className="flex items-baseline justify-between gap-3">
              <dt className="text-sm text-muted-foreground">{meterLabel(chart.meter)}</dt>
              <dd className="text-lg font-semibold tabular-nums">
                {`${formatAmount(chart.periods.reduce((sum, period) => sum + period.total, 0))} ${chart.displayUnit}`}
              </dd>
            </div>
          ))}
        </dl>
      )}
    </DashboardCard>
  );
}

export function ProjectLimitsCard({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { rows, isPending } = useProjectLimits(apiClients);
  return (
    <DashboardCard title={t("projectLimits.title")} isPending={isPending} isError={false} onRetry={() => undefined}>
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("projectLimits.none")}</p>
      ) : (
        <ProjectLimitsList rows={rows} />
      )}
    </DashboardCard>
  );
}

export function UnreadNotificationsCard({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const paths = useScopePaths();
  const query = useQuery({
    queryKey: ["dashboard-unread-count"],
    queryFn: async () => await apiClients.notification.getUnreadCount({}),
  });

  return (
    <DashboardCard
      title={t("projectDashboard.notifications")}
      isPending={query.isPending}
      isError={query.isError}
      onRetry={() => void query.refetch()}
    >
      <Link to={paths.project("notifications")} className="flex items-baseline gap-3 hover:underline">
        <span className="text-3xl font-semibold tabular-nums">{String(query.data?.unreadCount ?? 0n)}</span>
        <span className="text-sm text-muted-foreground">{t("projectDashboard.unreadNotifications")}</span>
      </Link>
    </DashboardCard>
  );
}
