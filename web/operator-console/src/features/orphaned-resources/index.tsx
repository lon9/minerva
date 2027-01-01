import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { OrphanedResource } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import { Button, DataTable, type DataTableColumn, EmptyState, FormField, PageHeader, Select } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { filterByKind, formatAge, missingOwners, totalOrphans } from "./model";
import { ORPHANED_RESOURCES_QUERY_KEY } from "./query-keys";

// Radix Select cannot hold an empty value, so "every kind" is a sentinel.
const ALL_KINDS = "__all__";

interface OrphanedResourcesFeatureProps {
  /** Injected so the age column is deterministic in tests. */
  now?: () => Date;
}

const rowId = (r: OrphanedResource): string => `${r.kind}/${r.clusterId}/${r.namespace}/${r.name}`;

/**
 * Operator view of CRDs whose Project or Environment Project Service no longer
 * has (ADR-0082 Decision 4). It is read-only: removal stays an operator
 * decision, so nothing here deletes.
 *
 * The check runs on demand in application-admin (it lists every workload
 * cluster), so there is no polling and no refetch on window focus - it runs on
 * opening the page and whenever the operator asks. A failed check shows the error and never an
 * empty state, so an outage is not read as "no orphans".
 */
export default function OrphanedResourcesFeature({
  now = () => new Date(),
}: OrphanedResourcesFeatureProps): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);
  const [kindParam, setKindParam] = useQueryParam("kind");
  const [query, setQuery] = useQueryParam("q");
  const tableLabels = useTableLabels(t("orphanedResources.filter"));

  const { data, error, isFetching, refetch } = useQuery({
    queryKey: ORPHANED_RESOURCES_QUERY_KEY,
    queryFn: () => apiClients.applicationPlatformAdmin.listOrphanedResources({}),
    refetchOnWindowFocus: false,
  });

  const counts = data?.counts ?? [];
  const unreachable = data?.unreachableClusterIds ?? [];
  // A kind in the URL that the check does not know means "all kinds".
  const kind = counts.some((c) => c.kind === kindParam) ? kindParam : "";
  const resources = filterByKind(data?.resources ?? [], kind);
  const currentTime = now();
  // React Query keeps the last successful data when a re-check fails or while
  // one runs. Showing it then would put an old "No orphaned resources" next to
  // a failure, so a result is shown only for a check that just succeeded.
  const result = error || isFetching ? undefined : data;

  const columns: readonly DataTableColumn<OrphanedResource>[] = [
    { id: "kind", header: t("orphanedResources.kind"), sortValue: (r) => r.kind, cell: (r) => r.kind },
    {
      id: "name",
      header: t("orphanedResources.name"),
      sortValue: (r) => r.name,
      cell: (r) => <span className="font-mono text-sm">{r.name}</span>,
    },
    { id: "cluster", header: t("orphanedResources.cluster"), cell: (r) => (r.clusterId === "" ? "—" : r.clusterId) },
    {
      id: "namespace",
      header: t("orphanedResources.namespace"),
      cell: (r) => <span className="font-mono text-sm">{r.namespace === "" ? "—" : r.namespace}</span>,
    },
    {
      id: "projectId",
      header: t("orphanedResources.projectId"),
      cell: (r) => <span className="font-mono text-sm">{r.projectId}</span>,
    },
    {
      id: "environmentId",
      header: t("orphanedResources.environmentId"),
      cell: (r) => <span className="font-mono text-sm">{r.environmentId}</span>,
    },
    { id: "missing", header: t("orphanedResources.missingColumn"), cell: (r) => t(missingOwners(r)) },
    { id: "age", header: t("orphanedResources.age"), cell: (r) => formatAge(r.createTime, currentTime) },
  ];

  const kindOptions = [
    { value: ALL_KINDS, label: t("orphanedResources.allKinds") },
    ...counts.map((c) => ({ value: c.kind, label: c.kind })),
  ];

  return (
    <div className="p-8 space-y-6">
      <PageHeader
        title={t("orphanedResources.title")}
        description={t("orphanedResources.description")}
        actions={
          <Button variant="outline" onClick={() => void refetch()} disabled={isFetching}>
            {isFetching ? t("orphanedResources.checking") : t("orphanedResources.checkAgain")}
          </Button>
        }
        className="pb-0"
      />

      {result?.checkTime ? (
        <p className="text-sm text-muted-foreground">
          {t("orphanedResources.checkedAt", { date: formatDateTime(timestampDate(result.checkTime), currentLocale()) })}
        </p>
      ) : null}

      {error ? (
        <LoadError title={t("orphanedResources.checkFailed")} error={error} onRetry={() => void refetch()} />
      ) : null}

      {result && (
        <>
          <ul className="flex flex-wrap gap-3">
            {counts.map((c) => (
              <li
                key={c.kind}
                data-testid={`count-${c.kind}`}
                className={`px-3 py-2 border rounded-md text-sm ${c.count > 0 ? "border-destructive bg-destructive-muted text-destructive" : "border-input"}`}
              >
                {c.kind}: <span className="font-semibold">{c.count}</span>
              </li>
            ))}
          </ul>

          {unreachable.length > 0 && (
            <div role="alert" className="p-4 border border-warning rounded-md bg-warning-muted text-warning">
              {t("orphanedResources.unreachable", { clusters: unreachable.join(", ") })}
            </div>
          )}

          {result.truncated && (
            <div role="status" className="p-4 border border-warning rounded-md bg-warning-muted text-warning">
              {t("orphanedResources.truncated")}
            </div>
          )}

          {totalOrphans(counts) === 0 && unreachable.length === 0 ? (
            <EmptyState title={t("orphanedResources.empty")} description={t("orphanedResources.emptyDescription")} />
          ) : (
            <>
              <div className="w-64">
                <FormField label={t("orphanedResources.kind")}>
                  {(controlProps) => (
                    <Select
                      {...controlProps}
                      options={kindOptions}
                      value={kind === "" ? ALL_KINDS : kind}
                      onValueChange={(value) => setKindParam(value === ALL_KINDS ? "" : value)}
                    />
                  )}
                </FormField>
              </div>

              <DataTable
                columns={columns}
                data={resources}
                getRowId={rowId}
                labels={tableLabels}
                filterText={(r) =>
                  `${r.kind} ${r.name} ${r.clusterId} ${r.namespace} ${r.projectId} ${r.environmentId}`
                }
                query={query}
                onQueryChange={setQuery}
                emptyState={
                  <EmptyState
                    title={t("orphanedResources.noKindRows", { kind })}
                    description={result.truncated ? t("orphanedResources.cutOff") : undefined}
                  />
                }
              />
            </>
          )}
        </>
      )}
    </div>
  );
}
