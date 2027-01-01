import { Granularity, type UsageSeries } from "@minerva/api-client";
import { convertQuantity } from "@minerva/shell";

const SECONDS_PER_HOUR = 3600;
const SECONDS_PER_DAY = 86400;
const MILLIS_PER_SECOND = 1000;
const DAYS_PER_YEAR = 365;

export const RANGE_KEYS = ["24h", "7d", "30d", "12m"] as const;
export type RangeKey = (typeof RANGE_KEYS)[number];

export const RANGE_LABEL_KEYS: Record<RangeKey, string> = {
  "24h": "usage.range24h",
  "7d": "usage.range7d",
  "30d": "usage.range30d",
  "12m": "usage.range12m",
};

export function isRangeKey(value: string | null): value is RangeKey {
  return (RANGE_KEYS as readonly string[]).includes(value ?? "");
}

const RANGES: Record<RangeKey, { granularity: Granularity; seconds: number }> = {
  "24h": { granularity: Granularity.HOUR, seconds: SECONDS_PER_DAY },
  "7d": { granularity: Granularity.DAY, seconds: 7 * SECONDS_PER_DAY },
  "30d": { granularity: Granularity.DAY, seconds: 30 * SECONDS_PER_DAY },
  "12m": { granularity: Granularity.MONTH, seconds: DAYS_PER_YEAR * SECONDS_PER_DAY },
};

export interface UsageRange {
  granularity: Granularity;
  startSeconds: number;
  endSeconds: number;
}

export function usageRange(key: RangeKey, nowSeconds: number): UsageRange {
  const { granularity, seconds } = RANGES[key];
  return { granularity, startSeconds: nowSeconds - seconds, endSeconds: nowSeconds };
}

function floorToPeriod(granularity: Granularity, seconds: number): number {
  if (granularity === Granularity.HOUR) return Math.floor(seconds / SECONDS_PER_HOUR) * SECONDS_PER_HOUR;
  if (granularity === Granularity.DAY) return Math.floor(seconds / SECONDS_PER_DAY) * SECONDS_PER_DAY;
  const d = new Date(seconds * MILLIS_PER_SECOND);
  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1) / MILLIS_PER_SECOND;
}

function nextPeriod(granularity: Granularity, start: number): number {
  if (granularity === Granularity.HOUR) return start + SECONDS_PER_HOUR;
  if (granularity === Granularity.DAY) return start + SECONDS_PER_DAY;
  const d = new Date(start * MILLIS_PER_SECOND);
  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 1) / MILLIS_PER_SECOND;
}

/** Every UTC period start in [start, end), so periods the server omitted (no usage) still get a slot. */
export function periodStarts(granularity: Granularity, startSeconds: number, endSeconds: number): number[] {
  const starts: number[] = [];
  for (let s = floorToPeriod(granularity, startSeconds); s < endSeconds; s = nextPeriod(granularity, s)) {
    starts.push(s);
  }
  return starts;
}

export interface Segment {
  service: string;
  value: number;
}

export interface ChartPeriod {
  startSeconds: number;
  segments: Segment[];
  total: number;
  /** False when any series is missing data for part of this period. */
  complete: boolean;
  /** False only when the server reported the period but had no complete data (not the same as 0). */
  hasData: boolean;
}

export interface MeterChart {
  meter: string;
  unit: string;
  displayUnit: string;
  /** Services in first-seen order; "" is the unsplit total when the server did not group by service. */
  services: string[];
  periods: ChartPeriod[];
  maxTotal: number;
}

function pointSeconds(point: { startTime?: { seconds: bigint } }): number {
  return point.startTime ? Number(point.startTime.seconds) : 0;
}

/** One stacked chart per meter, laid out on `axis` (see periodStarts). */
export function buildMeterCharts(series: readonly UsageSeries[], axis: readonly number[]): MeterChart[] {
  const order: string[] = [];
  const byMeter = new Map<string, UsageSeries[]>();
  for (const s of series) {
    if (!byMeter.has(s.meter)) {
      byMeter.set(s.meter, []);
      order.push(s.meter);
    }
    byMeter.get(s.meter)?.push(s);
  }

  return order.map((meter) => {
    const group = byMeter.get(meter) ?? [];
    const unit = group[0].unit;
    const displayUnit = convertQuantity(unit, "0").unit;
    const services = group.map((s) => s.service);

    const periods = axis.map((startSeconds): ChartPeriod => {
      const segments: Segment[] = [];
      let complete = true;
      let hasData = true;
      let reported = false;
      let anyQuantity = false;
      for (const s of group) {
        const point = s.points.find((p) => pointSeconds(p) === startSeconds);
        if (!point) continue;
        reported = true;
        if (!point.complete) complete = false;
        if (point.quantity === undefined) continue;
        anyQuantity = true;
        segments.push({ service: s.service, value: convertQuantity(unit, point.quantity).value });
      }
      if (reported && !anyQuantity) hasData = false;
      const total = segments.reduce((sum, seg) => sum + seg.value, 0);
      return { startSeconds, segments, total, complete, hasData };
    });

    return { meter, unit, displayUnit, services, periods, maxTotal: Math.max(0, ...periods.map((p) => p.total)) };
  });
}
