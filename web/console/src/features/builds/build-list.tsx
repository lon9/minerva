import { type ApiClients, type Build, getErrorMessage } from "@minerva/api-client";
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
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  type DataTableFacet,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  PageHeader,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { isFailed } from "../../lib/resource-status";
import { AnalyzeFailureDialog } from "../ai/analyze-failure-dialog";
import { useAiAvailable } from "../ai/use-ai-available";
import { formatDuration } from "./build-duration";
import { BuildLogs } from "./build-logs";
import { BuildPhaseBadge, failureReason, isBuildInFlight, isBuildRunning } from "./build-phase";
import { BuildTriggerForm } from "./build-trigger-form";

interface BuildListProps {
  apiClients: ApiClients;
}

const SHORT_COMMIT_LENGTH = 7;

export function BuildList({ apiClients }: BuildListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const { projectId, environmentId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [facetValues, setFacetValues] = useFacetParams(["app"]);
  const [triggerOpen, setTriggerOpen] = useState(false);
  const [logsBuild, setLogsBuild] = useState<{ id: string; applicationId: string; follow: boolean } | null>(null);
  const [analyzeBuildId, setAnalyzeBuildId] = useState<string | null>(null);
  const [cancelBuildId, setCancelBuildId] = useState<string | null>(null);
  const queryClient = useQueryClient();
  const aiAvailable = useAiAvailable(apiClients, projectId);
  const tableLabels = useTableLabels(t("builds.filter"));

  const applicationsQuery = useQuery({
    queryKey: ["applications", projectId, environmentId],
    queryFn: async () => await apiClients.applicationAdmin.listApplications({ projectId, environmentId }),
  });

  const cancelMutation = useMutation({
    mutationFn: async (buildId: string) =>
      await apiClients.buildAdmin.cancelBuild({ projectId, environmentId, buildId }),
    onSuccess: async () => {
      toast({ title: t("builds.cancel.done") });
      await queryClient.invalidateQueries({ queryKey: ["builds"] });
    },
    onError: (err: unknown) =>
      toast({ title: getErrorMessage(err, t("builds.cancel.failed")), variant: "destructive" }),
    onSettled: () => setCancelBuildId(null),
  });

  const pages = useCursorPages(`${projectId}/${environmentId}`);
  const buildsQuery = useQuery({
    queryKey: ["builds", projectId, environmentId, pages.token],
    queryFn: async () =>
      await apiClients.buildAdmin.listBuilds({
        projectId,
        environmentId,
        ...(pages.token ? { pageToken: pages.token } : {}),
      }),
  });
  useLiveRefetch(buildsQuery, {
    isPending: (data) => data.builds.some(isBuildInFlight),
    notificationKeys: ["build_id"],
  });
  const builds: readonly Build[] = buildsQuery.data?.builds ?? [];

  const applications = applicationsQuery.data?.applications ?? [];
  const applicationName = (applicationId: string): string =>
    applications.find((app) => app.applicationId === applicationId)?.displayName ?? "";

  const facets: readonly DataTableFacet<Build>[] = [
    {
      id: "app",
      label: t("builds.columns.application"),
      allLabel: t("builds.allApplications"),
      options: applications.map((app) => ({ value: app.applicationId, label: app.displayName })),
      value: (row) => row.applicationId,
    },
  ];

  const columns: readonly DataTableColumn<Build>[] = [
    {
      id: "application",
      header: t("builds.columns.application"),
      sortValue: (row) => applicationName(row.applicationId),
      cell: (row) =>
        row.applicationId === "" ? (
          <span className="text-muted-foreground">{t("builds.noApplication")}</span>
        ) : (
          applicationName(row.applicationId) || <ShortIdCell id={row.applicationId} />
        ),
    },
    {
      id: "commit",
      header: t("builds.columns.commit"),
      cell: (row) => <span className="font-mono text-xs">{row.resolvedCommit.slice(0, SHORT_COMMIT_LENGTH)}</span>,
    },
    { id: "phase", header: t("builds.columns.phase"), cell: (row) => <BuildPhaseBadge build={row} /> },
    {
      id: "started",
      header: t("builds.columns.started"),
      sortValue: (row) => Number((row.startTime ?? row.createTime)?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.startTime ?? row.createTime} />,
    },
    {
      id: "duration",
      header: t("builds.columns.duration"),
      cell: (row) =>
        row.startTime && row.completionTime
          ? formatDuration(Number(row.completionTime.seconds) - Number(row.startTime.seconds))
          : "",
    },
    {
      id: "image",
      header: t("builds.columns.image"),
      cell: (row) => (
        <span className="block max-w-64 truncate font-mono text-xs" title={row.imageRef}>
          {row.imageRef}
        </span>
      ),
    },
    { id: "detail", header: t("builds.columns.detail"), cell: (row) => failureReason(row) },
    { id: "id", header: t("builds.columns.id"), cell: (row) => <ShortIdCell id={row.buildId} /> },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <div className="flex gap-2">
          {(row.logsRef || isBuildRunning(row)) && (
            <Button
              variant="outline"
              size="xs"
              onClick={() =>
                setLogsBuild({ id: row.buildId, applicationId: row.applicationId, follow: isBuildRunning(row) })
              }
            >
              {t("builds.logs.open")}
            </Button>
          )}
          {isBuildInFlight(row) && (
            <Button variant="outline" size="xs" onClick={() => setCancelBuildId(row.buildId)}>
              {t("builds.cancel.button")}
            </Button>
          )}
          {aiAvailable && isFailed(row.status) && (
            <Button variant="outline" size="xs" onClick={() => setAnalyzeBuildId(row.buildId)}>
              {t("ai.analyzeButton")}
            </Button>
          )}
        </div>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("builds.title")}
        description={t("builds.description")}
        actions={<Button onClick={() => setTriggerOpen(true)}>{t("builds.trigger")}</Button>}
      />

      <Dialog open={triggerOpen} onOpenChange={setTriggerOpen}>
        <DialogContent aria-describedby={undefined} className="max-h-[90vh] max-w-xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t("builds.trigger")}</DialogTitle>
          </DialogHeader>
          <BuildTriggerForm
            apiClients={apiClients}
            projectId={projectId}
            environmentId={environmentId}
            applications={applicationsQuery.data?.applications ?? []}
            onTriggered={() => {
              setTriggerOpen(false);
              toast({ title: t("builds.triggered") });
            }}
          />
        </DialogContent>
      </Dialog>

      <Dialog open={logsBuild !== null} onOpenChange={(open) => !open && setLogsBuild(null)}>
        <DialogContent aria-describedby={undefined} className="max-w-3xl">
          <DialogHeader>
            <DialogTitle>
              {t("builds.logs.title", {
                id: [applicationName(logsBuild?.applicationId ?? ""), logsBuild?.id].filter(Boolean).join(" "),
              })}
            </DialogTitle>
          </DialogHeader>
          {logsBuild && (
            <div className="mt-4">
              <BuildLogs
                apiClients={apiClients}
                projectId={projectId}
                environmentId={environmentId}
                buildId={logsBuild.id}
                follow={logsBuild.follow}
              />
            </div>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={cancelBuildId !== null}
        onOpenChange={(open) => !open && setCancelBuildId(null)}
        title={t("builds.cancel.title")}
        description={t("builds.cancel.description", { id: cancelBuildId ?? "" })}
        confirmLabel={t("builds.cancel.confirm")}
        cancelLabel={t("builds.cancel.keep")}
        pending={cancelMutation.isPending}
        onConfirm={() => cancelBuildId && cancelMutation.mutate(cancelBuildId)}
      />

      <AnalyzeFailureDialog
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        target={analyzeBuildId ? { case: "buildId", value: analyzeBuildId } : null}
        onClose={() => setAnalyzeBuildId(null)}
      />

      {buildsQuery.isError ? (
        <LoadError title={t("builds.loadFailed")} error={buildsQuery.error} onRetry={() => buildsQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={builds}
          ariaLabel={t("builds.title")}
          getRowId={(row) => row.buildId}
          labels={tableLabels}
          filterText={(row) =>
            `${row.buildId} ${row.imageRef} ${row.resolvedCommit} ${applicationName(row.applicationId)}`
          }
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          query={query}
          onQueryChange={setQuery}
          loading={buildsQuery.isPending}
          emptyState={<EmptyState title={t("builds.empty")} description={t("builds.emptyDescription")} />}
        />
      )}
      <CursorPager pages={pages} nextToken={buildsQuery.data?.nextPageToken ?? ""} />
    </div>
  );
}
