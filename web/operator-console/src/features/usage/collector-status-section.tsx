import type { OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import { DataTable, type DataTableColumn, EmptyState, StatusBadge } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { formatLag } from "./model";
import { formatPeriod } from "./usage-shared";

type Source = Awaited<ReturnType<OperatorApiClients["meteringPlatform"]["getCollectorStatus"]>>["sources"][number];

/** Per-source health of the metering collectors: how far behind they are, what failed, and the last error. */
export function CollectorStatusSection({ api }: { api: OperatorApiClients["meteringPlatform"] }): React.ReactElement {
  const { t } = useTranslation();
  const tableLabels = useTableLabels(t("operatorUsage.collector.filter"));
  const query = useQuery({
    queryKey: ["metering-collector-status"],
    queryFn: () => api.getCollectorStatus({}),
    refetchOnWindowFocus: false,
  });

  // A source with failures on record is still being retried; only one with none has never run.
  const neverOkLabel = (s: Source): string =>
    s.failedPeriodStartTimes.length > 0 ? t("operatorUsage.collector.retrying") : t("operatorUsage.collector.neverRan");

  const columns: readonly DataTableColumn<Source>[] = [
    {
      id: "source",
      header: t("operatorUsage.collector.source"),
      sortValue: (s) => s.source,
      cell: (s) => <span className="font-mono text-sm">{s.source}</span>,
    },
    {
      id: "lastOk",
      header: t("operatorUsage.collector.lastOk"),
      cell: (s) => formatPeriod(s.lastOkPeriodStartTime?.seconds),
    },
    { id: "lag", header: t("operatorUsage.collector.lag"), cell: (s) => formatLag(s.lagSeconds, neverOkLabel(s)) },
    {
      id: "failed",
      header: t("operatorUsage.collector.failedPeriods"),
      cell: (s) =>
        s.failedPeriodStartTimes.length > 0 ? (
          <StatusBadge tone="destructive">{s.failedPeriodStartTimes.length}</StatusBadge>
        ) : (
          s.failedPeriodStartTimes.length
        ),
    },
    { id: "gaps", header: t("operatorUsage.collector.gaps"), cell: (s) => s.gapPeriods },
    { id: "error", header: t("operatorUsage.collector.lastError"), cell: (s) => s.lastError },
  ];

  return (
    <section aria-label={t("operatorUsage.collector.title")} className="space-y-3">
      <h2 className="text-xl font-semibold">{t("operatorUsage.collector.title")}</h2>
      {query.isError ? (
        <LoadError
          title={t("operatorUsage.collector.loadFailed")}
          error={query.error}
          onRetry={() => query.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={query.data?.sources ?? []}
          getRowId={(s) => s.source}
          labels={tableLabels}
          loading={query.isPending}
          emptyState={<EmptyState title={t("operatorUsage.collector.empty")} />}
        />
      )}
    </section>
  );
}
