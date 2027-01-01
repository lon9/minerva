import { Granularity } from "@minerva/api-client";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { MeterChart } from "./model";
import { formatAmount, UsageChart } from "./usage-chart";

const chart: MeterChart = {
  meter: "compute_cpu",
  displayUnit: "core-hours",
  services: ["application"],
  maxTotal: 12345,
  periods: [
    {
      startSeconds: 0,
      hasData: true,
      complete: true,
      total: 12345,
      segments: [{ service: "application", value: 12345 }],
    },
  ],
} as unknown as MeterChart;

describe("formatAmount", () => {
  it("groups thousands and keeps three significant digits", () => {
    expect(formatAmount(12345)).toBe("12,300");
    expect(formatAmount(0.12345)).toBe("0.123");
  });
});

describe("UsageChart", () => {
  it("labels the vertical axis with the peak value", () => {
    render(<UsageChart chart={chart} granularity={Granularity.DAY} serviceIndex={new Map([["application", 0]])} />);
    expect(screen.getByTestId("usage-axis-max").textContent).toBe("12,300");
  });

  it("lists every period's value in a keyboard-reachable table", () => {
    render(<UsageChart chart={chart} granularity={Granularity.DAY} serviceIndex={new Map([["application", 0]])} />);
    const summary = screen.getByText("Show values");
    expect(summary.tagName).toBe("SUMMARY");
    const table = screen.getByRole("table", { name: /Values by period/ });
    expect(table.textContent).toContain("1970-01-01");
    expect(table.textContent).toContain("12,300");
  });
});
