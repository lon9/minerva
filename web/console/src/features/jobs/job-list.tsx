import { type ApiClients, type Job, ResourcePhase } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import {
  CursorPager,
  LoadError,
  TimestampCell,
  useCursorPages,
  useFacetParams,
  useQueryParam,
  useTableLabels,
} from "@minerva/shell";
import {
  Button,
  DataTable,
  type DataTableColumn,
  type DataTableFacet,
  EmptyState,
  PageHeader,
  tableLinkClassName,
} from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { JobCreateDialog } from "./job-create-dialog";
import { isJobPending, JobStatusBadge, jobTitle } from "./job-status";

const PHASE_FACETS: readonly { value: string; phase: ResourcePhase; labelKey: string }[] = [
  { value: "available", phase: ResourcePhase.AVAILABLE, labelKey: "jobs.phase.available" },
  { value: "inProgress", phase: ResourcePhase.IN_PROGRESS, labelKey: "jobs.phase.inProgress" },
  { value: "failed", phase: ResourcePhase.FAILED, labelKey: "jobs.phase.failed" },
  { value: "stopped", phase: ResourcePhase.STOPPED, labelKey: "jobs.phase.stopped" },
];

export function JobList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { projectId, environmentId } = useCurrentProject();
  const paths = useScopePaths();
  const [query, setQuery] = useQueryParam("q");
  const [facetValues, setFacetValues] = useFacetParams(["status"]);
  const tableLabels = useTableLabels(t("jobs.filter"));
  const [createOpen, setCreateOpen] = useState(false);

  const pages = useCursorPages(`${projectId}/${environmentId}`);
  const jobsQuery = useQuery({
    queryKey: ["jobs", projectId, environmentId, pages.token],
    queryFn: async () =>
      await apiClients.jobAdmin.listJobs({
        projectId,
        environmentId,
        ...(pages.token ? { pageToken: pages.token } : {}),
      }),
  });
  useLiveRefetch(jobsQuery, { isPending: (data) => data.jobs.some(isJobPending), notificationKeys: ["job_id"] });
  const jobs: readonly Job[] = jobsQuery.data?.jobs ?? [];

  const detailPath = (job: Job): string => paths.environment(`jobs/${formatScopedParam(jobTitle(job), job.jobId)}`);

  const facets: readonly DataTableFacet<Job>[] = [
    {
      id: "status",
      label: t("jobs.columns.status"),
      allLabel: t("table.allStatuses"),
      options: PHASE_FACETS.map((facet) => ({ value: facet.value, label: t(facet.labelKey) })),
      value: (row) => PHASE_FACETS.find((facet) => facet.phase === row.status?.phase)?.value ?? "",
    },
  ];

  const columns: readonly DataTableColumn<Job>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => jobTitle(row),
      cell: (row) => (
        <Link to={detailPath(row)} className={tableLinkClassName}>
          {jobTitle(row)}
        </Link>
      ),
    },
    { id: "status", header: t("jobs.columns.status"), cell: (row) => <JobStatusBadge job={row} /> },
    {
      id: "schedule",
      header: t("jobs.columns.schedule"),
      cell: (row) =>
        row.settings?.schedule ? (
          <span className="font-mono text-xs">{row.settings.schedule}</span>
        ) : (
          <span className="text-muted-foreground">{t("jobs.manualOnly")}</span>
        ),
    },
    {
      id: "lastSchedule",
      header: t("jobs.columns.lastSchedule"),
      sortValue: (row) => Number(row.lastScheduleTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.lastScheduleTime} />,
    },
    {
      id: "lastSuccess",
      header: t("jobs.columns.lastSuccess"),
      sortValue: (row) => Number(row.lastSuccessTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.lastSuccessTime} />,
    },
    {
      id: "created",
      header: t("common.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("jobs.title")}
        description={t("jobs.description")}
        actions={<Button onClick={() => setCreateOpen(true)}>{t("jobs.create")}</Button>}
      />
      <JobCreateDialog apiClients={apiClients} open={createOpen} onOpenChange={setCreateOpen} />
      {jobsQuery.isError ? (
        <LoadError title={t("jobs.loadFailed")} error={jobsQuery.error} onRetry={() => jobsQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={jobs}
          ariaLabel={t("jobs.title")}
          getRowId={(row) => row.jobId}
          labels={tableLabels}
          filterText={(row) => `${jobTitle(row)} ${row.name}`}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={jobsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("jobs.empty")}
              description={t("jobs.emptyDescription")}
              action={<Button onClick={() => setCreateOpen(true)}>{t("jobs.create")}</Button>}
            />
          }
        />
      )}
      <CursorPager pages={pages} nextToken={jobsQuery.data?.nextPageToken ?? ""} />
    </div>
  );
}
