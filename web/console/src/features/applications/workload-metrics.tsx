import { type ApiClients, getErrorMessage, type MetricPoint, WorkloadKind, WorkloadMetric } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Select } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useState } from "react";

const SECONDS_PER_HOUR = 3600;
const MILLIS_PER_SECOND = 1000;
const HOURS_PER_DAY = 24;

const RANGES = {
  "1h": { seconds: SECONDS_PER_HOUR, labelKey: "lastHour" },
  "6h": { seconds: 6 * SECONDS_PER_HOUR, labelKey: "last6Hours" },
  "24h": { seconds: HOURS_PER_DAY * SECONDS_PER_HOUR, labelKey: "last24Hours" },
  "7d": { seconds: 7 * HOURS_PER_DAY * SECONDS_PER_HOUR, labelKey: "last7Days" },
} as const;
type RangeKey = keyof typeof RANGES;

interface MetricSpec {
  nameKey: string;
  // Converts the server's value (base SI units, ratio) to the displayed one.
  display: (value: number) => number;
  unit: string;
}

const BYTES_PER_MIB = 1024 * 1024;
const PERCENT = 100;
const MILLIS_PER_SECOND_LATENCY = 1000;

const METRICS: ReadonlyArray<readonly [WorkloadMetric, MetricSpec]> = [
  [WorkloadMetric.REQUEST_RATE, { nameKey: "requestRate", display: (v) => v, unit: "req/s" }],
  [WorkloadMetric.ERROR_RATE, { nameKey: "errorRate", display: (v) => v * PERCENT, unit: "%" }],
  [WorkloadMetric.LATENCY_P50, { nameKey: "latencyP50", display: (v) => v * MILLIS_PER_SECOND_LATENCY, unit: "ms" }],
  [WorkloadMetric.LATENCY_P95, { nameKey: "latencyP95", display: (v) => v * MILLIS_PER_SECOND_LATENCY, unit: "ms" }],
  [WorkloadMetric.LATENCY_P99, { nameKey: "latencyP99", display: (v) => v * MILLIS_PER_SECOND_LATENCY, unit: "ms" }],
  [WorkloadMetric.CPU_USAGE, { nameKey: "cpuUsage", display: (v) => v, unit: "cores" }],
  [WorkloadMetric.MEMORY_USAGE, { nameKey: "memoryUsage", display: (v) => v / BYTES_PER_MIB, unit: "MiB" }],
  [WorkloadMetric.READY_REPLICAS, { nameKey: "readyReplicas", display: (v) => v, unit: "" }],
];

const CHART_WIDTH = 600;
const CHART_HEIGHT = 160;
const SIGNIFICANT_DIGITS = 3;

function pointMillis(point: MetricPoint): number {
  return point.time ? Number(point.time.seconds) * MILLIS_PER_SECOND : 0;
}

function formatValue(value: number, spec: MetricSpec): string {
  const shown = Number(spec.display(value).toPrecision(SIGNIFICANT_DIGITS));
  return spec.unit ? `${shown} ${spec.unit}` : `${shown}`;
}

// Scales the points to the SVG box; a flat series is drawn mid-height.
function chartPath(points: readonly MetricPoint[]): string {
  const times = points.map(pointMillis);
  const values = points.map((point) => point.value);
  const minTime = Math.min(...times);
  const timeSpan = Math.max(...times) - minTime || 1;
  const minValue = Math.min(...values);
  const valueSpan = Math.max(...values) - minValue;
  return points
    .map((point, index) => {
      const x = ((times[index] - minTime) / timeSpan) * CHART_WIDTH;
      const y =
        valueSpan === 0 ? CHART_HEIGHT / 2 : CHART_HEIGHT - ((point.value - minValue) / valueSpan) * CHART_HEIGHT;
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
}

interface WorkloadMetricsProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  workloadKind: WorkloadKind;
  workloadId: string;
}

export function WorkloadMetrics({
  apiClients,
  projectId,
  environmentId,
  workloadKind,
  workloadId,
}: WorkloadMetricsProps): React.ReactElement {
  const { t } = useTranslation();
  const [metric, setMetric] = useState(WorkloadMetric.REQUEST_RATE);
  const [range, setRange] = useState<RangeKey>("1h");
  const spec = (METRICS.find(([value]) => value === metric) ?? METRICS[0])[1];

  const { data, error, isPending } = useQuery({
    queryKey: ["workload-metrics", projectId, environmentId, workloadKind, workloadId, metric, range],
    queryFn: async () => {
      const endSeconds = Math.floor(Date.now() / MILLIS_PER_SECOND);
      return await apiClients.workloadObs.getWorkloadMetrics({
        projectId,
        environmentId,
        workloadKind,
        workloadId,
        metric,
        startTime: { seconds: BigInt(endSeconds - RANGES[range].seconds) },
        endTime: { seconds: BigInt(endSeconds) },
      });
    },
  });
  const points = data?.points ?? [];
  const latest = points.at(-1);

  return (
    <section aria-label={t("workload.metrics.title")}>
      <h2 className="mb-3 text-lg font-semibold">{t("workload.metrics.title")}</h2>
      <div className="mb-3 flex flex-wrap gap-3">
        <div className="w-52">
          <label htmlFor={`metric-${workloadId}`} className="mb-1 block text-sm font-medium">
            {t("workload.metrics.metric")}
          </label>
          <Select
            id={`metric-${workloadId}`}
            options={METRICS.map(([value, { nameKey }]) => ({
              value: String(value),
              label: t(`workload.metrics.names.${nameKey}`),
            }))}
            value={String(metric)}
            onValueChange={(next) => setMetric(Number(next) as WorkloadMetric)}
          />
        </div>
        <div className="w-52">
          <label htmlFor={`range-${workloadId}`} className="mb-1 block text-sm font-medium">
            {t("workload.metrics.range")}
          </label>
          <Select
            id={`range-${workloadId}`}
            options={(Object.keys(RANGES) as RangeKey[]).map((key) => ({
              value: key,
              label: t(`workload.metrics.ranges.${RANGES[key].labelKey}`),
            }))}
            value={range}
            onValueChange={(next) => setRange(next as RangeKey)}
          />
        </div>
      </div>
      {error && (
        <p role="alert" className="text-destructive">
          {getErrorMessage(error, t("workload.metrics.failed"))}
        </p>
      )}
      {!error && isPending && <p className="text-muted-foreground">{t("workload.metrics.loading")}</p>}
      {!error && !isPending && points.length === 0 && (
        <p className="text-muted-foreground">{t("workload.metrics.empty")}</p>
      )}
      {!error && latest && (
        <>
          <svg
            role="img"
            aria-label={t("workload.metrics.chartLabel", {
              metric: t(`workload.metrics.names.${spec.nameKey}`),
              range: t(`workload.metrics.ranges.${RANGES[range].labelKey}`),
            })}
            viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`}
            className="w-full max-w-2xl rounded bg-muted"
          >
            <polyline fill="none" stroke="currentColor" strokeWidth="2" points={chartPath(points)} />
          </svg>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("workload.metrics.latest", { value: formatValue(latest.value, spec) })}
          </p>
        </>
      )}
    </section>
  );
}
