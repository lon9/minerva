import { readFileSync } from "node:fs";
import { describe, expect, test } from "vitest";
import { ResourcePhase } from "./gen/paas/common/v1/status_pb.js";
import { isBlocked, isSettled } from "./status.js";

describe("isSettled", () => {
  test.each([
    [ResourcePhase.AVAILABLE, true],
    [ResourcePhase.FAILED, true],
    [ResourcePhase.STOPPED, true],
    [ResourcePhase.DELETED, true],
    [ResourcePhase.IN_PROGRESS, false],
    [ResourcePhase.DELETING, false],
    [ResourcePhase.UNSPECIFIED, false],
  ])("phase %s settled=%s", (phase, want) => {
    expect(isSettled({ phase })).toBe(want);
  });

  test("an absent status is not settled", () => {
    expect(isSettled(undefined)).toBe(false);
  });
});

describe("isBlocked", () => {
  test.each([
    [{ phase: ResourcePhase.IN_PROGRESS, reason: "ImagePullFailed" }, true],
    [{ phase: ResourcePhase.IN_PROGRESS, reason: "CrashLoop" }, true],
    [{ phase: ResourcePhase.IN_PROGRESS, reason: "Pending" }, false],
    [{ phase: ResourcePhase.FAILED, reason: "ImagePullFailed" }, false],
  ])("%j blocked=%s", (status, want) => {
    expect(isBlocked(status)).toBe(want);
  });

  test("an absent status is not blocked", () => {
    expect(isBlocked(undefined)).toBe(false);
  });
});

// Golden fixtures shared with the other SDK languages (sdk/testdata/blocked.json).
describe("blocked fixtures", () => {
  const fixtures = JSON.parse(readFileSync(new URL("../../testdata/blocked.json", import.meta.url), "utf8")) as {
    cases: { name: string; phase: keyof typeof ResourcePhase; reason: string; blocked: boolean }[];
  };

  test.each(fixtures.cases)("$name", ({ phase, reason, blocked }) => {
    expect(isBlocked({ phase: ResourcePhase[phase], reason })).toBe(blocked);
  });
});
