import { Granularity, type UsageSeries } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { buildMeterCharts, periodStarts, usageRange } from "./model";

const DAY_SECONDS = 86400;
const HOUR_SECONDS = 3600;
const OCT_1 = Date.UTC(2026, 9, 1) / 1000;

function series(
  meter: string,
  unit: string,
  service: string,
  points: Array<[number, string | undefined, boolean]>,
): UsageSeries {
  return {
    meter,
    unit,
    service,
    points: points.map(([start, quantity, complete]) => ({
      startTime: { seconds: BigInt(start) },
      quantity,
      complete,
    })),
  } as unknown as UsageSeries;
}

describe("usageRange", () => {
  const now = OCT_1 + 5 * HOUR_SECONDS + 123;

  it("asks for hourly points over the last 24 hours", () => {
    expect(usageRange("24h", now)).toEqual({
      granularity: Granularity.HOUR,
      startSeconds: now - DAY_SECONDS,
      endSeconds: now,
    });
  });

  it("asks for monthly points over the last year", () => {
    const r = usageRange("12m", now);
    expect(r.granularity).toBe(Granularity.MONTH);
    expect(r.endSeconds - r.startSeconds).toBe(365 * DAY_SECONDS);
  });
});

describe("periodStarts", () => {
  it("lists every UTC day the range touches, including days without usage", () => {
    const starts = periodStarts(Granularity.DAY, OCT_1 + 3600, OCT_1 + 2 * DAY_SECONDS + 3600);
    expect(starts).toEqual([OCT_1, OCT_1 + DAY_SECONDS, OCT_1 + 2 * DAY_SECONDS]);
  });

  it("steps by calendar month in UTC", () => {
    const starts = periodStarts(Granularity.MONTH, Date.UTC(2026, 0, 15) / 1000, Date.UTC(2026, 2, 2) / 1000);
    expect(starts).toEqual([Date.UTC(2026, 0, 1) / 1000, Date.UTC(2026, 1, 1) / 1000, Date.UTC(2026, 2, 1) / 1000]);
  });
});

describe("buildMeterCharts", () => {
  const axis = [OCT_1, OCT_1 + DAY_SECONDS, OCT_1 + 2 * DAY_SECONDS];

  it("stacks services per period within one chart per meter", () => {
    const charts = buildMeterCharts(
      [
        series("compute_cpu", "core_seconds", "application", [[OCT_1, "3600", true]]),
        series("compute_cpu", "core_seconds", "function", [[OCT_1, "7200", true]]),
      ],
      axis,
    );

    expect(charts).toHaveLength(1);
    expect(charts[0].meter).toBe("compute_cpu");
    expect(charts[0].displayUnit).toBe("core-hours");
    expect(charts[0].services).toEqual(["application", "function"]);
    expect(charts[0].periods[0].segments).toEqual([
      { service: "application", value: 1 },
      { service: "function", value: 2 },
    ]);
    expect(charts[0].periods[0].total).toBe(3);
    expect(charts[0].maxTotal).toBe(3);
  });

  it("treats a period the server returned no point for as zero usage", () => {
    const [chart] = buildMeterCharts([series("build", "seconds", "", [[OCT_1, "60", true]])], axis);

    expect(chart.periods).toHaveLength(3);
    expect(chart.periods[1]).toMatchObject({ total: 0, complete: true, hasData: true });
  });

  it("marks a period without any complete data as missing, not zero", () => {
    const [chart] = buildMeterCharts([series("build", "seconds", "", [[OCT_1 + DAY_SECONDS, undefined, false]])], axis);

    expect(chart.periods[1]).toMatchObject({ complete: false, hasData: false, total: 0 });
  });

  it("keeps a partially complete period's quantity but flags it incomplete", () => {
    const [chart] = buildMeterCharts([series("build", "seconds", "", [[OCT_1, "120", false]])], axis);

    expect(chart.periods[0]).toMatchObject({ complete: false, hasData: true, total: 2 });
  });

  it("flags a period incomplete when any service's point is incomplete", () => {
    const [chart] = buildMeterCharts(
      [
        series("compute_cpu", "core_seconds", "application", [[OCT_1, "3600", true]]),
        series("compute_cpu", "core_seconds", "function", [[OCT_1, "3600", false]]),
      ],
      axis,
    );

    expect(chart.periods[0].complete).toBe(false);
  });

  it("returns one chart per meter in the order the server sent them", () => {
    const charts = buildMeterCharts(
      [series("compute_memory", "byte_seconds", "", []), series("build", "seconds", "", [])],
      axis,
    );

    expect(charts.map((c) => c.meter)).toEqual(["compute_memory", "build"]);
  });
});
