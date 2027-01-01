import { type JobRun, JobRunTrigger } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useTableLabels } from "@minerva/shell";
import { DataTable, type DataTableColumn, EmptyState } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { formatDuration } from "../builds/build-duration";
import { useJobContext } from "./job-context";
import { isRunActive, RunStatusBadge } from "./job-status";

const TRIGGER_KEYS: Partial<Record<JobRunTrigger, string>> = {
  [JobRunTrigger.MANUAL]: "manual",
  [JobRunTrigger.SCHEDULE]: "schedule",
};

// The recent runs of one Job, newest first. History is volatile (the last 10 scheduled runs per
// outcome and the manual runs of the last 7 days), so the tab says so rather than imply a full log.
export function JobRunsTab(): React.ReactElement {
  const { t } = useTranslation();
  const { projectId, environmentId } = useCurrentProject();
  const { job, apiClients } = useJobContext();
  const tableLabels = useTableLabels(t("jobs.runs.filter"));

  const runsQuery = useQuery({
    queryKey: ["job-runs", projectId, environmentId, job.jobId],
    queryFn: async () => await apiClients.jobAdmin.listJobRuns({ projectId, environmentId, jobId: job.jobId }),
  });
  useLiveRefetch(runsQuery, { isPending: (data) => data.runs.some(isRunActive), notificationKeys: ["job_id"] });
  const runs: readonly JobRun[] = runsQuery.data?.runs ?? [];

  const columns: readonly DataTableColumn<JobRun>[] = [
    { id: "run", header: t("jobs.runs.run"), cell: (row) => <span className="font-mono text-xs">{row.runName}</span> },
    { id: "status", header: t("jobs.columns.status"), cell: (row) => <RunStatusBadge run={row} /> },
    {
      id: "trigger",
      header: t("jobs.runs.trigger"),
      cell: (row) => t(`jobs.trigger.${TRIGGER_KEYS[row.trigger] ?? "unknown"}`),
    },
    {
      id: "started",
      header: t("jobs.runs.started"),
      sortValue: (row) => Number(row.startTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.startTime} />,
    },
    {
      id: "duration",
      header: t("jobs.runs.duration"),
      cell: (row) =>
        row.startTime && row.completionTime
          ? formatDuration(Number(row.completionTime.seconds) - Number(row.startTime.seconds))
          : "",
    },
    { id: "failedPods", header: t("jobs.runs.failedPods"), cell: (row) => row.failedPods },
  ];

  if (runsQuery.isError) {
    return <LoadError title={t("jobs.runs.loadFailed")} error={runsQuery.error} onRetry={() => runsQuery.refetch()} />;
  }
  return (
    <div className="grid gap-3">
      <p className="text-sm text-muted-foreground">{t("jobs.runs.retention")}</p>
      <DataTable
        columns={columns}
        data={runs}
        ariaLabel={t("jobs.tabs.runs")}
        getRowId={(row) => row.runName}
        labels={tableLabels}
        loading={runsQuery.isPending}
        emptyState={<EmptyState title={t("jobs.runs.empty")} description={t("jobs.runs.emptyDescription")} />}
      />
    </div>
  );
}
