import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { OrphanedResourceSchema, OrphanKindCountSchema } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { filterByKind, formatAge, missingOwners, totalOrphans } from "./model";

const NOW = new Date("2026-10-07T00:00:00Z");

describe("totalOrphans", () => {
  it("sums the per-kind counts", () => {
    const counts = [
      create(OrphanKindCountSchema, { kind: "Application", count: 2 }),
      create(OrphanKindCountSchema, { kind: "Build", count: 0 }),
      create(OrphanKindCountSchema, { kind: "Job", count: 3 }),
    ];

    expect(totalOrphans(counts)).toBe(5);
  });

  it("is zero without any counts", () => {
    expect(totalOrphans([])).toBe(0);
  });
});

describe("missingOwners", () => {
  it.each([
    [{ projectMissing: true, environmentMissing: false }, "orphanedResources.missing.project"],
    [{ projectMissing: false, environmentMissing: true }, "orphanedResources.missing.environment"],
    [{ projectMissing: true, environmentMissing: true }, "orphanedResources.missing.projectAndEnvironment"],
  ])("names the i18n key of what Project Service no longer has for %j", (flags, want) => {
    expect(missingOwners(create(OrphanedResourceSchema, flags))).toBe(want);
  });
});

describe("filterByKind", () => {
  const resources = [
    create(OrphanedResourceSchema, { kind: "Application", name: "a" }),
    create(OrphanedResourceSchema, { kind: "Build", name: "b" }),
  ];

  it("keeps everything for an empty kind", () => {
    expect(filterByKind(resources, "")).toHaveLength(2);
  });

  it("keeps only the chosen kind", () => {
    expect(filterByKind(resources, "Build").map((r) => r.name)).toEqual(["b"]);
  });
});

describe("formatAge", () => {
  it.each([
    [new Date("2026-10-04T18:00:00Z"), "2d"],
    [new Date("2026-10-06T19:00:00Z"), "5h"],
    [new Date("2026-10-06T23:30:00Z"), "30m"],
    [new Date("2026-10-06T23:59:50Z"), "<1m"],
  ])("shows %s as %s", (createdAt, want) => {
    expect(formatAge(timestampFromDate(createdAt), NOW)).toBe(want);
  });

  it("shows a dash when the resource has no creation time", () => {
    expect(formatAge(undefined, NOW)).toBe("—");
  });
});
