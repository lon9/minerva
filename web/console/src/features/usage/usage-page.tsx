import { type ApiClients, GroupBy } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam } from "@minerva/shell";
import { EmptyState, FormField, PageHeader, Select, Skeleton } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useMemo } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import {
  buildMeterCharts,
  isRangeKey,
  type MeterChart,
  periodStarts,
  RANGE_KEYS,
  RANGE_LABEL_KEYS,
  type RangeKey,
  usageRange,
} from "./model";
import { ProjectLimitsList, useProjectLimits } from "./project-limits";
import { formatAmount, SERVICE_SWATCHES, UsageChart, useMeterLabel } from "./usage-chart";

const MILLIS_PER_SECOND = 1000;
const DEFAULT_RANGE: RangeKey = "7d";

interface UsagePageProps {
  apiClients: ApiClients;
}

function serviceTotals(chart: MeterChart): Array<{ service: string; value: number }> {
  return chart.services.map((service) => ({
    service,
    value: chart.periods.reduce(
      (sum, period) => sum + (period.segments.find((seg) => seg.service === service)?.value ?? 0),
      0,
    ),
  }));
}

function MeterTable({ chart }: { chart: MeterChart }): React.ReactElement {
  const { t } = useTranslation();
  const totals = serviceTotals(chart);
  const label = useMeterLabel()(chart.meter);
  return (
    <table aria-label={t("usage.totalsLabel", { meter: label })} className="mb-6 w-full max-w-2xl text-sm">
      <caption className="sr-only">{t("usage.totalsCaption", { meter: label })}</caption>
      <thead>
        <tr className="text-left">
          <th className="py-1 font-medium">{t("usage.service")}</th>
          <th className="py-1 font-medium">{t("usage.total")}</th>
        </tr>
      </thead>
      <tbody>
        {totals.map(({ service, value }) => (
          <tr key={service}>
            <td className="py-1">{service || t("usage.allServices")}</td>
            <td className="py-1">{`${formatAmount(value)} ${chart.displayUnit}`}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function UsagePage({ apiClients }: UsagePageProps): React.ReactElement {
  const { t } = useTranslation();
  const meterLabel = useMeterLabel();
  const { projectId } = useCurrentProject();
  const [rangeParam, setRangeParam] = useQueryParam("range");
  const range: RangeKey = isRangeKey(rangeParam) ? rangeParam : DEFAULT_RANGE;

  const { data, error, isPending, refetch } = useQuery({
    queryKey: ["metering-usage", projectId, range],
    enabled: projectId !== "",
    queryFn: async () => {
      const { granularity, startSeconds, endSeconds } = usageRange(range, Math.floor(Date.now() / MILLIS_PER_SECOND));
      const response = await apiClients.metering.getProjectUsage({
        projectId,
        startTime: { seconds: BigInt(startSeconds) },
        endTime: { seconds: BigInt(endSeconds) },
        granularity,
        groupBy: GroupBy.SERVICE,
      });
      return { response, granularity, axis: periodStarts(granularity, startSeconds, endSeconds) };
    },
  });

  const charts = useMemo(() => (data ? buildMeterCharts(data.response.series, data.axis) : []), [data]);
  const serviceIndex = useMemo(() => {
    const index = new Map<string, number>();
    for (const chart of charts) {
      for (const service of chart.services) if (!index.has(service)) index.set(service, index.size);
    }
    return index;
  }, [charts]);
  const incomplete = data?.response.incompletePeriods ?? 0;
  const limits = useProjectLimits(apiClients);

  return (
    <div className="p-8">
      <PageHeader title={t("usage.title")} description={t("usage.description")} />
      {limits.rows.length > 0 && (
        <section aria-label={t("projectLimits.title")} className="mb-6 max-w-md">
          <h2 className="mb-2 text-sm font-medium">{t("projectLimits.title")}</h2>
          <ProjectLimitsList rows={limits.rows} />
        </section>
      )}
      <div className="mb-4 max-w-xs">
        <FormField label={t("usage.range")}>
          {(controlProps) => (
            <Select
              {...controlProps}
              value={range}
              onValueChange={(value) => setRangeParam(value === DEFAULT_RANGE ? "" : value)}
              options={RANGE_KEYS.map((key) => ({ value: key, label: t(RANGE_LABEL_KEYS[key]) }))}
            />
          )}
        </FormField>
      </div>
      {error ? (
        <LoadError title={t("usage.loadFailed")} error={error} onRetry={() => refetch()} />
      ) : isPending ? (
        <Skeleton className="h-40 w-full max-w-2xl" />
      ) : (
        <>
          {incomplete > 0 && (
            <p role="status" className="mb-4 rounded-md bg-warning-muted p-3 text-sm text-warning">
              {t(incomplete === 1 ? "usage.incompleteSingle" : "usage.incompleteMultiple", { count: incomplete })}
            </p>
          )}
          {charts.length === 0 ? (
            <EmptyState title={t("usage.empty")} description={t("usage.emptyDescription")} />
          ) : (
            <>
              <ul aria-label={t("usage.services")} className="mb-4 flex flex-wrap gap-4 text-sm">
                {[...serviceIndex.entries()].map(([service, index]) => (
                  <li key={service} className="flex items-center gap-2">
                    <span
                      aria-hidden
                      className={`inline-block h-3 w-3 rounded-sm ${SERVICE_SWATCHES[index % SERVICE_SWATCHES.length]}`}
                    />
                    {service || t("usage.allServices")}
                  </li>
                ))}
              </ul>
              {charts.map((chart) => (
                <section key={chart.meter} aria-label={meterLabel(chart.meter)}>
                  <UsageChart chart={chart} granularity={data!.granularity} serviceIndex={serviceIndex} />
                  <MeterTable chart={chart} />
                </section>
              ))}
            </>
          )}
        </>
      )}
    </div>
  );
}
