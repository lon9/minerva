import { type ProjectDeletionSummary, ProjectState } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { CursorPager, LoadError, useCursorPages, useQueryParam, useTableLabels } from "@minerva/shell";
import { DataTable, type DataTableColumn, EmptyState, FormField, PageHeader, Select, StatusBadge } from "@minerva/ui";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import React from "react";
import { Link } from "react-router-dom";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import {
  formatGraceRemaining,
  hasFailedTask,
  isAwaitingOperator,
  projectStateLabelKey,
  projectStateName,
  settledTaskCount,
  taskCountsTotal,
} from "./model";
import { PROJECT_DELETIONS_QUERY_KEY } from "./query-keys";

const PAGE_SIZE = 50;
const STATE_FILTER_OPTIONS = [ProjectState.DELETE_REQUESTED, ProjectState.DELETING, ProjectState.DELETED];
// Radix Select cannot hold an empty value, so "every state" is a sentinel.
const ALL_STATES = "__all__";

interface ProjectDeletionsFeatureProps {
  /** Injected so the grace-period countdown is deterministic in tests. */
  now?: () => Date;
}

/** The state the `?state=` param names; an unknown value means no filter. */
function stateFromParam(value: string): ProjectState | null {
  return STATE_FILTER_OPTIONS.find((state) => projectStateName(state) === value) ?? null;
}

/**
 * Operator view of every Project on its way out (ADR-0077 Decision 1):
 * DELETE_REQUESTED (inside the grace period), DELETING (cascade running) and
 * DELETED (tombstone). A Project with a FAILED cascade task is flagged - it
 * stays DELETING until the Operator retries or skips that task on the detail
 * page. The state filter lives in the URL (`?state=`).
 */
export default function ProjectDeletionsFeature({
  now = () => new Date(),
}: ProjectDeletionsFeatureProps): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);
  const [stateParam, setStateParam] = useQueryParam("state");
  const [query, setQuery] = useQueryParam("q");
  const tableLabels = useTableLabels(t("projectDeletions.filter"));
  const stateFilter = stateFromParam(stateParam);
  const pages = useCursorPages(stateFilter === null ? "" : projectStateName(stateFilter));

  const deletionsQuery = useQuery({
    queryKey: [...PROJECT_DELETIONS_QUERY_KEY, stateFilter, pages.token],
    queryFn: () =>
      apiClients.projectPlatformAdmin.listProjectDeletions({
        stateFilter: stateFilter === null ? [] : [stateFilter],
        pageSize: PAGE_SIZE,
        pageToken: pages.token,
      }),
    // Keep the current rows and pager on screen while the next page/filter loads.
    placeholderData: keepPreviousData,
  });

  const currentTime = now();
  const columns: readonly DataTableColumn<ProjectDeletionSummary>[] = [
    {
      id: "name",
      header: t("projectDeletions.project"),
      sortValue: (row) => row.name,
      cell: (row) => (
        <Link
          to={`/project-deletions/${row.projectId}`}
          state={{ projectName: row.name }}
          className="text-primary hover:underline"
        >
          {row.name}
        </Link>
      ),
    },
    {
      id: "state",
      header: t("projectDeletions.state"),
      cell: (row) => (
        <span className="flex flex-wrap items-center gap-2">
          <StatusBadge tone={row.state === ProjectState.DELETED ? "neutral" : "warning"}>
            {t(projectStateLabelKey(row.state))}
          </StatusBadge>
          {isAwaitingOperator(row.status) ? (
            <StatusBadge tone="destructive" title={row.status?.message}>
              {t("projectDeletions.awaitingOperator")}
            </StatusBadge>
          ) : null}
        </span>
      ),
    },
    {
      id: "grace",
      header: t("projectDeletions.grace"),
      cell: (row) =>
        row.state === ProjectState.DELETE_REQUESTED
          ? formatGraceRemaining(row.gracePeriodExpireTime, currentTime, t("projectDeletions.expired"))
          : "—",
    },
    {
      id: "progress",
      header: t("projectDeletions.progress"),
      cell: (row) =>
        taskCountsTotal(row.taskCounts) === 0 ? (
          "—"
        ) : (
          <span className="flex items-center gap-2">
            {t("projectDeletions.done", {
              done: settledTaskCount(row.taskCounts),
              total: taskCountsTotal(row.taskCounts),
            })}
            {hasFailedTask(row.taskCounts) ? (
              <StatusBadge tone="destructive">
                {t("projectDeletions.failed", { count: row.taskCounts?.failed })}
              </StatusBadge>
            ) : null}
          </span>
        ),
    },
  ];

  const stateOptions = [
    { value: ALL_STATES, label: t("projectDeletions.allStates") },
    ...STATE_FILTER_OPTIONS.map((state) => ({ value: projectStateName(state), label: t(projectStateLabelKey(state)) })),
  ];

  return (
    <div className="p-8">
      <PageHeader title={t("projectDeletions.title")} description={t("projectDeletions.description")} />

      <div className="mb-4 w-64">
        <FormField label={t("projectDeletions.state")}>
          {(controlProps) => (
            <Select
              {...controlProps}
              options={stateOptions}
              value={stateFilter === null ? ALL_STATES : projectStateName(stateFilter)}
              onValueChange={(value) => setStateParam(value === ALL_STATES ? "" : value)}
            />
          )}
        </FormField>
      </div>

      {deletionsQuery.isError ? (
        <LoadError
          title={t("projectDeletions.loadFailed")}
          error={deletionsQuery.error}
          onRetry={() => deletionsQuery.refetch()}
        />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={deletionsQuery.data?.deletions ?? []}
            getRowId={(row) => row.projectId}
            labels={tableLabels}
            filterText={(row) => row.name}
            query={query}
            onQueryChange={setQuery}
            loading={deletionsQuery.isPending}
            emptyState={
              <EmptyState title={t("projectDeletions.empty")} description={t("projectDeletions.emptyDescription")} />
            }
          />
          <CursorPager pages={pages} nextToken={deletionsQuery.data?.nextPageToken ?? ""} />
        </>
      )}
    </div>
  );
}
