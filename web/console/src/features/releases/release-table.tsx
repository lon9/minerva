import { type ApiClients, type Build, getErrorMessage, type Release, RolloutType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import {
  CursorPager,
  LoadError,
  ShortIdCell,
  TimestampCell,
  useCursorPages,
  useFacetParams,
  useQueryParam,
  useTableLabels,
} from "@minerva/shell";
import { Button, DataTable, type DataTableColumn, type DataTableFacet, EmptyState, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { isFailed } from "../../lib/resource-status";
import { AnalyzeFailureDialog } from "../ai/analyze-failure-dialog";
import { useAiAvailable } from "../ai/use-ai-available";
import { CanarySteps } from "./canary-steps";
import { encodeCursor, pagesToFetch } from "./release-cursor";
import {
  failureReason,
  isAwaitingPromotion,
  isReleaseInFlight,
  isSuperseded,
  RELEASE_PHASE_KEYS,
  ReleasePhaseBadge,
  releasePhaseKey,
} from "./release-phase";

const SHORT_COMMIT_LENGTH = 7;

const STRATEGY_KEYS: Record<number, string> = {
  [RolloutType.ROLLING_UPDATE]: "releases.strategy.rollingUpdate",
  [RolloutType.CANARY]: "releases.strategy.canary",
};

interface ReleaseTableApplication {
  applicationId: string;
  displayName: string;
}

interface ReleaseTableProps {
  apiClients: ApiClients;
  /** The Applications whose Releases are listed; ListReleases takes one Application, so each is fetched in turn. */
  applications: readonly ReleaseTableApplication[];
  /** Adds an Application column; only useful when more than one Application is listed. */
  showApplication?: boolean;
  /** Mirrors the loading state of whatever resolved `applications`. */
  parentLoading?: boolean;
}

/**
 * The Releases of one or more Applications with Promote / Rollback, shared by
 * the Environment's Releases page and the Application's Releases tab.
 */
export function ReleaseTable({
  apiClients,
  applications,
  showApplication = false,
  parentLoading = false,
}: ReleaseTableProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const [facetValues, setFacetValues] = useFacetParams(["status"]);
  const [query, setQuery] = useQueryParam("q");
  const [analyzeReleaseId, setAnalyzeReleaseId] = useState<string | null>(null);
  const aiAvailable = useAiAvailable(apiClients, projectId);
  const tableLabels = useTableLabels(t("releases.filter"));

  const applicationIds = applications.map((application) => application.applicationId);
  const scopeKey = applicationIds.join(",");
  const applicationNames = new Map(
    applications.map((application) => [application.applicationId, application.displayName]),
  );

  const pages = useCursorPages(scopeKey);
  const releasesQuery = useQuery({
    queryKey: ["releases", projectId, environmentId, scopeKey, pages.token],
    queryFn: async () => {
      const results = await Promise.all(
        pagesToFetch(applicationIds, pages.token).map(async ({ applicationId, pageToken }) => {
          const page = await apiClients.releaseAdmin.listReleases({
            projectId,
            environmentId,
            applicationId,
            ...(pageToken ? { pageToken } : {}),
          });
          return { applicationId, releases: page.releases, next: page.nextPageToken ?? "" };
        }),
      );
      const next = Object.fromEntries(results.filter((r) => r.next !== "").map((r) => [r.applicationId, r.next]));
      return { releases: results.flatMap((r) => r.releases), nextPageToken: encodeCursor(next) };
    },
    enabled: applicationIds.length > 0,
  });
  useLiveRefetch(releasesQuery, {
    isPending: (data) => data.releases.some(isReleaseInFlight),
    notificationKeys: ["release_id"],
  });
  const releases: readonly Release[] = releasesQuery.data?.releases ?? [];

  // A Release names its Build by id only; the commit is what a person recognises.
  // Only to name the commit of a Release's Build; a Build past the first page falls back to its short id.
  const buildsQuery = useQuery({
    queryKey: ["builds", projectId, environmentId, scopeKey],
    queryFn: async () => {
      const responses = await Promise.all(
        applicationIds.map(
          async (applicationId) => await apiClients.buildAdmin.listBuilds({ projectId, environmentId, applicationId }),
        ),
      );
      return { builds: responses.flatMap((response) => response.builds) };
    },
    enabled: applicationIds.length > 0,
  });
  const buildsById = new Map<string, Build>((buildsQuery.data?.builds ?? []).map((build) => [build.buildId, build]));

  const refresh = async (): Promise<void> => {
    await queryClient.invalidateQueries({ queryKey: ["releases", projectId, environmentId, scopeKey] });
  };

  const promoteMutation = useMutation({
    mutationFn: async (releaseId: string) =>
      await apiClients.releaseAdmin.promoteRelease({ projectId, environmentId, releaseId }),
    onSuccess: async () => {
      toast({ title: t("releases.promoted") });
      await refresh();
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("releases.promoteFailed")), variant: "destructive" }),
  });

  const rollbackMutation = useMutation({
    mutationFn: async (releaseId: string) =>
      await apiClients.releaseAdmin.rollbackRelease({ projectId, environmentId, releaseId }),
    onSuccess: async () => {
      toast({ title: t("releases.rolledBack") });
      await refresh();
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("releases.rollbackFailed")), variant: "destructive" }),
  });

  const isBusy = promoteMutation.isPending || rollbackMutation.isPending;

  const applicationColumn: DataTableColumn<Release> = {
    id: "application",
    header: t("releases.columns.application"),
    sortValue: (row) => applicationNames.get(row.applicationId) ?? row.applicationId,
    cell: (row) => applicationNames.get(row.applicationId) ?? <ShortIdCell id={row.applicationId} />,
  };

  // Narrows the page shown, as the other lists' status filters do.
  const facets: readonly DataTableFacet<Release>[] = [
    {
      id: "status",
      label: t("releases.columns.phase"),
      allLabel: t("table.allStatuses"),
      options: RELEASE_PHASE_KEYS.map((key) => ({ value: key, label: t(`releases.phase.${key}`) })),
      value: releasePhaseKey,
    },
  ];

  const columns: readonly DataTableColumn<Release>[] = [
    ...(showApplication ? [applicationColumn] : []),
    { id: "phase", header: t("releases.columns.phase"), cell: (row) => <ReleasePhaseBadge release={row} /> },
    {
      id: "created",
      header: t("releases.columns.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
    {
      id: "build",
      header: t("releases.columns.build"),
      cell: (row) => {
        const build = buildsById.get(row.buildId);
        if (!build) return <ShortIdCell id={row.buildId} />;
        return (
          <span className="inline-flex items-center gap-2">
            <span className="font-mono text-xs">
              {build.resolvedCommit.slice(0, SHORT_COMMIT_LENGTH) || t("releases.noBuild")}
            </span>
            <TimestampCell timestamp={build.startTime ?? build.createTime} />
          </span>
        );
      },
    },
    {
      id: "strategy",
      header: t("releases.columns.strategy"),
      cell: (row) => {
        const key = STRATEGY_KEYS[row.rolloutStrategy?.type ?? 0];
        return key ? t(key) : "";
      },
    },
    {
      id: "traffic",
      header: t("releases.columns.traffic"),
      sortValue: (row) => row.trafficPercentage,
      cell: (row) => `${row.trafficPercentage}%`,
    },
    {
      id: "detail",
      header: t("releases.columns.detail"),
      cell: (row) => (
        <>
          {failureReason(row)}
          <CanarySteps release={row} />
        </>
      ),
    },
    {
      id: "release",
      header: t("releases.columns.id"),
      sortValue: (row) => row.releaseId,
      cell: (row) => <ShortIdCell id={row.releaseId} />,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <>
          {isAwaitingPromotion(row) && (
            <Button size="xs" disabled={isBusy} onClick={() => promoteMutation.mutate(row.releaseId)}>
              {t("releases.promote")}
            </Button>
          )}
          {isSuperseded(row) && (
            <Button
              size="xs"
              variant="outline"
              disabled={isBusy}
              onClick={() => rollbackMutation.mutate(row.releaseId)}
            >
              {t("releases.rollback")}
            </Button>
          )}
          {aiAvailable && isFailed(row.status) && (
            <Button size="xs" variant="outline" onClick={() => setAnalyzeReleaseId(row.releaseId)}>
              {t("ai.analyzeButton")}
            </Button>
          )}
        </>
      ),
    },
  ];

  return (
    <>
      <AnalyzeFailureDialog
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        target={analyzeReleaseId ? { case: "releaseId", value: analyzeReleaseId } : null}
        onClose={() => setAnalyzeReleaseId(null)}
      />
      {releasesQuery.isError ? (
        <LoadError
          title={t("releases.loadFailed")}
          error={releasesQuery.error}
          onRetry={() => releasesQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={releases}
          getRowId={(row) => row.releaseId}
          labels={tableLabels}
          filterText={(row) => `${row.releaseId} ${row.buildId} ${buildsById.get(row.buildId)?.resolvedCommit ?? ""}`}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={parentLoading || (applicationIds.length > 0 && releasesQuery.isPending)}
          emptyState={<EmptyState title={t("releases.empty")} description={t("releases.emptyDescription")} />}
        />
      )}
      {applicationIds.length > 0 && <CursorPager pages={pages} nextToken={releasesQuery.data?.nextPageToken ?? ""} />}
    </>
  );
}
