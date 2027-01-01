import { describe, expect, it } from "vitest";
import { formatLag, formatQuantity, rangeSeconds, usageRecordsToCsv } from "./model";

describe("formatQuantity", () => {
  it("never shows a missing quantity as zero", () => {
    expect(formatQuantity("core_seconds", undefined, "no data")).toBe("no data");
  });

  it("shows a real zero as zero", () => {
    expect(formatQuantity("core_seconds", "0", "no data")).toBe("0 core-hours");
  });

  it("rounds to three significant digits", () => {
    expect(formatQuantity("core_seconds", String(12345.678 * 3600), "no data")).toBe("12300 core-hours");
  });
});

describe("formatLag", () => {
  it.each([
    [undefined, "never"],
    [90n, "1m"],
    [5400n, "1h 30m"],
    [200000n, "2d 7h"],
  ])("formats %s as %s", (seconds, want) => {
    expect(formatLag(seconds, "never")).toBe(want);
  });
});

describe("rangeSeconds", () => {
  it("ends at the start of the next UTC day so today is included", () => {
    const now = Date.UTC(2026, 9, 23, 12, 30) / 1000;

    const { startSeconds, endSeconds } = rangeSeconds("7d", now);

    expect(endSeconds).toBe(Date.UTC(2026, 9, 24) / 1000);
    expect(startSeconds).toBe(Date.UTC(2026, 9, 17) / 1000);
  });
});

describe("usageRecordsToCsv", () => {
  it("writes a header, one line per record and escapes commas and quotes", () => {
    const csv = usageRecordsToCsv([
      {
        projectId: "p1",
        clusterId: "c1",
        service: "app,lication",
        meter: "compute_cpu",
        periodStartTime: { seconds: BigInt(Date.UTC(2026, 9, 1) / 1000), nanos: 0 },
        organizationId: 'org "1"',
        quantity: "12.5",
        unit: "core_seconds",
        complete: true,
        incompleteHours: 0,
      },
      {
        projectId: "p2",
        clusterId: "c1",
        service: "application",
        meter: "compute_cpu",
        periodStartTime: { seconds: BigInt(Date.UTC(2026, 9, 1) / 1000), nanos: 0 },
        organizationId: "org-2",
        quantity: undefined,
        unit: "core_seconds",
        complete: false,
        incompleteHours: 24,
      },
    ] as any);

    const lines = csv.trimEnd().split("\n");
    expect(lines[0]).toBe(
      "project_id,cluster_id,service,meter,period_start,organization_id,quantity,unit,complete,incomplete_hours",
    );
    expect(lines[1]).toBe('p1,c1,"app,lication",compute_cpu,2026-10-01T00:00:00Z,"org ""1""",12.5,core_seconds,true,0');
    expect(lines[2]).toBe("p2,c1,application,compute_cpu,2026-10-01T00:00:00Z,org-2,,core_seconds,false,24");
  });
});
