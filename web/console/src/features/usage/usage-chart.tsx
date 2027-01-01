import { Granularity } from "@minerva/api-client";
import { currentLocale, useTranslation } from "@minerva/i18n";
import React from "react";
import type { MeterChart } from "./model";

const MILLIS_PER_SECOND = 1000;
const CHART_WIDTH = 600;
const CHART_HEIGHT = 160;
const BAR_GAP_RATIO = 0.2;
const SIGNIFICANT_DIGITS = 3;
const TWO_DIGITS = 2;

// One class per service, assigned in the order services first appear across all charts, so a
// service keeps its colour from chart to chart. Tailwind needs the full class names present.
export const SERVICE_FILLS = [
  "fill-blue-500",
  "fill-emerald-500",
  "fill-amber-500",
  "fill-violet-500",
  "fill-rose-500",
  "fill-cyan-500",
  "fill-lime-500",
] as const;
export const SERVICE_SWATCHES = [
  "bg-blue-500",
  "bg-emerald-500",
  "bg-amber-500",
  "bg-violet-500",
  "bg-rose-500",
  "bg-cyan-500",
  "bg-lime-500",
] as const;

export function formatAmount(value: number): string {
  return new Intl.NumberFormat(currentLocale(), { maximumSignificantDigits: SIGNIFICANT_DIGITS }).format(value);
}

const pad = (n: number): string => String(n).padStart(TWO_DIGITS, "0");

/** UTC label for one period start, matching the server's UTC period boundaries. */
export function formatPeriod(granularity: Granularity, startSeconds: number): string {
  const d = new Date(startSeconds * MILLIS_PER_SECOND);
  const date = `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}`;
  if (granularity === Granularity.MONTH) return date;
  const day = `${date}-${pad(d.getUTCDate())}`;
  return granularity === Granularity.HOUR ? `${day} ${pad(d.getUTCHours())}:00` : day;
}

interface UsageChartProps {
  chart: MeterChart;
  granularity: Granularity;
  /** Service -> palette index, shared by every chart on the page. */
  serviceIndex: ReadonlyMap<string, number>;
}

/** The meter's name for people; an unknown meter keeps its catalog name. */
export function useMeterLabel(): (meter: string) => string {
  const { t } = useTranslation();
  return (meter) => {
    // Catalog names are snake_case, locale keys lowerCamelCase.
    const key = meter.replace(/_(\w)/g, (_, letter: string) => letter.toUpperCase());
    return t(`usage.meters.${key}`, { defaultValue: meter });
  };
}

/** Stacked bars, one per period. A period without complete data is drawn as a dashed outline, never as 0. */
export function UsageChart({ chart, granularity, serviceIndex }: UsageChartProps): React.ReactElement {
  const { t } = useTranslation();
  const slot = CHART_WIDTH / Math.max(1, chart.periods.length);
  const barWidth = slot * (1 - BAR_GAP_RATIO);
  const scale = chart.maxTotal > 0 ? CHART_HEIGHT / chart.maxTotal : 0;
  const first = chart.periods[0];
  const last = chart.periods.at(-1);
  const label = useMeterLabel()(chart.meter);

  return (
    <figure className="mb-6">
      <figcaption className="mb-1 text-sm font-medium">
        {label} <span className="text-muted-foreground">({chart.displayUnit})</span>
      </figcaption>
      <div className="flex max-w-2xl justify-between text-xs text-muted-foreground">
        <span>{t("usage.axisMax")}</span>
        <span data-testid="usage-axis-max" className="tabular-nums">
          {formatAmount(chart.maxTotal)}
        </span>
      </div>
      <svg
        role="img"
        aria-label={t("usage.chartLabel", {
          meter: label,
          unit: chart.displayUnit,
          peak: formatAmount(chart.maxTotal),
        })}
        viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`}
        className="w-full max-w-2xl rounded bg-muted"
      >
        {chart.periods.map((period, index) => {
          const x = index * slot + (slot - barWidth) / 2;
          const label = formatPeriod(granularity, period.startSeconds);
          if (!period.hasData) {
            return (
              <rect
                key={period.startSeconds}
                x={x}
                y={0}
                width={barWidth}
                height={CHART_HEIGHT}
                fill="none"
                className="stroke-muted-foreground"
                strokeDasharray="4 3"
              >
                <title>{t("usage.noDataPeriod", { period: label })}</title>
              </rect>
            );
          }
          let top = CHART_HEIGHT;
          return (
            <g key={period.startSeconds}>
              <title>
                {t(period.complete ? "usage.periodTotal" : "usage.periodTotalIncomplete", {
                  period: label,
                  amount: formatAmount(period.total),
                  unit: chart.displayUnit,
                })}
              </title>
              {period.segments.map((segment) => {
                const height = segment.value * scale;
                top -= height;
                return (
                  <rect
                    key={segment.service}
                    x={x}
                    y={top}
                    width={barWidth}
                    height={height}
                    className={SERVICE_FILLS[(serviceIndex.get(segment.service) ?? 0) % SERVICE_FILLS.length]}
                  />
                );
              })}
              {!period.complete && (
                <rect
                  x={x}
                  y={top}
                  width={barWidth}
                  height={CHART_HEIGHT - top}
                  fill="none"
                  className="stroke-foreground"
                  strokeDasharray="3 2"
                />
              )}
            </g>
          );
        })}
      </svg>
      <details className="mt-1 max-w-2xl text-xs">
        <summary className="cursor-pointer text-muted-foreground">{t("usage.showValues")}</summary>
        <table aria-label={t("usage.valuesLabel", { unit: chart.displayUnit })} className="mt-1 w-full">
          <thead>
            <tr>
              <th scope="col" className="text-left font-medium">
                {t("usage.valuesPeriod")}
              </th>
              <th scope="col" className="text-right font-medium">
                {t("usage.valuesAmount", { unit: chart.displayUnit })}
              </th>
            </tr>
          </thead>
          <tbody>
            {chart.periods.map((period) => {
              const label = formatPeriod(granularity, period.startSeconds);
              return (
                <tr key={period.startSeconds}>
                  <th scope="row" className="text-left font-normal">
                    {label}
                  </th>
                  <td className="text-right tabular-nums">
                    {!period.hasData
                      ? t("usage.noDataShort")
                      : `${formatAmount(period.total)}${period.complete ? "" : ` ${t("usage.incompleteShort")}`}`}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </details>
      {first && last && (
        <div className="flex max-w-2xl justify-between text-xs text-muted-foreground">
          <span>{formatPeriod(granularity, first.startSeconds)}</span>
          <span>{formatPeriod(granularity, last.startSeconds)}</span>
        </div>
      )}
    </figure>
  );
}
