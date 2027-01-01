import type { OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import { Button, DataTable, type DataTableColumn, EmptyState, FormField, Select } from "@minerva/ui";
import { useInfiniteQuery } from "@tanstack/react-query";
import React from "react";
import { formatQuantity, METERS } from "./model";
import { meterFromParam, RangeSelect, rangeFromParam, timeRange } from "./usage-shared";

type ProjectUsage = Awaited<
  ReturnType<OperatorApiClients["meteringPlatform"]["listUsageAcrossProjects"]>
>["projects"][number];

/** The heaviest Projects for one meter over a range; the meter and range live in the URL. */
export function TopProjectsSection({ api }: { api: OperatorApiClients["meteringPlatform"] }): React.ReactElement {
  const { t } = useTranslation();
  const tableLabels = useTableLabels(t("operatorUsage.top.filter"));
  const [meterParam, setMeterParam] = useQueryParam("meter");
  const [rangeParam, setRangeParam] = useQueryParam("range");
  const meter = meterFromParam(meterParam);
  const range = rangeFromParam(rangeParam);

  const query = useInfiniteQuery({
    queryKey: ["metering-top-projects", meter, range],
    initialPageParam: "",
    queryFn: ({ pageParam }) => api.listUsageAcrossProjects({ meter, ...timeRange(range), pageToken: pageParam }),
    getNextPageParam: (last) => last.nextPageToken || undefined,
    refetchOnWindowFocus: false,
  });
  const pages = query.data?.pages ?? [];
  const unit = pages[0]?.unit ?? "";
  const missing = t("operatorUsage.noCompleteData");

  const columns: readonly DataTableColumn<ProjectUsage>[] = [
    {
      id: "projectId",
      header: t("operatorUsage.projectId"),
      sortValue: (p) => p.projectId,
      cell: (p) => <span className="font-mono text-sm">{p.projectId}</span>,
    },
    {
      id: "organizationId",
      header: t("operatorUsage.organizationId"),
      cell: (p) => <span className="font-mono text-sm">{p.organizationId}</span>,
    },
    { id: "usage", header: t("operatorUsage.usage"), cell: (p) => formatQuantity(unit, p.quantity, missing) },
    {
      id: "missing",
      header: t("operatorUsage.missingHours"),
      sortValue: (p) => p.incompleteHours,
      cell: (p) => p.incompleteHours,
    },
  ];

  return (
    <section aria-label={t("operatorUsage.top.title")} className="space-y-3">
      <h2 className="text-xl font-semibold">{t("operatorUsage.top.title")}</h2>
      <div className="flex flex-wrap items-end gap-3">
        <div className="w-56">
          <FormField label={t("operatorUsage.meter")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                options={METERS.map((m) => ({ value: m, label: m }))}
                value={meter}
                onValueChange={(next) => setMeterParam(next === METERS[0] ? "" : next)}
              />
            )}
          </FormField>
        </div>
        <div className="w-56">
          <RangeSelect
            label={t("operatorUsage.rangeLabel")}
            value={range}
            onChange={(next) => setRangeParam(next === "30d" ? "" : next)}
          />
        </div>
      </div>
      {query.isError ? (
        <LoadError title={t("operatorUsage.top.loadFailed")} error={query.error} onRetry={() => query.refetch()} />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={pages.flatMap((page) => page.projects)}
            getRowId={(p) => p.projectId}
            labels={tableLabels}
            loading={query.isPending}
            emptyState={<EmptyState title={t("operatorUsage.top.empty")} />}
          />
          {query.hasNextPage ? (
            <Button variant="outline" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
              {t("operatorUsage.loadMore")}
            </Button>
          ) : null}
        </>
      )}
    </section>
  );
}
