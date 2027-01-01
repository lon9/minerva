import { describe, expect, it } from "vitest";
import { formatDate, formatDateTime, formatNumber, formatRelativeTime } from "./format";

const NOW = new Date("2026-10-23T12:00:00Z");

describe("formatNumber", () => {
  it("groups digits per locale", () => {
    expect(formatNumber(1234567.5, "en")).toBe("1,234,567.5");
    expect(formatNumber(1234567.5, "ja")).toBe("1,234,567.5");
  });
});

describe("formatDate / formatDateTime", () => {
  const d = new Date("2026-10-23T03:04:05Z");
  it("formats the date in the given time zone and locale", () => {
    expect(formatDate(d, "en", "UTC")).toBe("Oct 23, 2026");
    expect(formatDate(d, "ja", "UTC")).toBe("2026/10/23");
  });
  it("formats date and time", () => {
    expect(formatDateTime(d, "en", "UTC")).toContain("Oct 23, 2026");
    expect(formatDateTime(d, "en", "UTC")).toContain("3:04");
  });
  it("names the time zone of a date and time", () => {
    expect(formatDateTime(d, "en", "UTC")).toContain("UTC");
    expect(formatDateTime(d, "ja", "Asia/Tokyo")).toMatch(/JST|GMT\+9/);
    expect(formatDate(d, "en", "UTC")).not.toContain("UTC");
  });
  it("accepts ISO strings and returns an em dash for invalid input", () => {
    expect(formatDate("2026-10-23T03:04:05Z", "en", "UTC")).toBe("Oct 23, 2026");
    expect(formatDate("not a date", "en", "UTC")).toBe("—");
  });
});

describe("formatRelativeTime", () => {
  it("uses the largest fitting unit in the past", () => {
    expect(formatRelativeTime(new Date("2026-10-23T11:57:00Z"), "en", NOW)).toBe("3 minutes ago");
    expect(formatRelativeTime(new Date("2026-10-21T12:00:00Z"), "en", NOW)).toBe("2 days ago");
  });
  it("handles the future", () => {
    expect(formatRelativeTime(new Date("2026-10-23T14:00:00Z"), "en", NOW)).toBe("in 2 hours");
  });
  it("renders seconds-level differences as now", () => {
    expect(formatRelativeTime(new Date("2026-10-23T11:59:50Z"), "en", NOW)).toBe("now");
  });
  it("localizes to Japanese", () => {
    expect(formatRelativeTime(new Date("2026-10-23T11:57:00Z"), "ja", NOW)).toBe("3 分前");
  });
});
