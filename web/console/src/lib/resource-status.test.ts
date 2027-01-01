import { ResourcePhase, type ResourceStatus } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { isBlocked, isInFlight, isSettled, phaseTone, statusDetail } from "./resource-status";

const status = (phase: ResourcePhase, reason = "", message = ""): ResourceStatus =>
  ({ phase, reason, message }) as ResourceStatus;

describe("resource status", () => {
  it("treats AVAILABLE, FAILED, STOPPED and DELETED as settled", () => {
    for (const phase of [ResourcePhase.AVAILABLE, ResourcePhase.FAILED, ResourcePhase.STOPPED, ResourcePhase.DELETED]) {
      expect(isSettled(status(phase))).toBe(true);
    }
  });

  it("treats IN_PROGRESS, DELETING and a missing status as not settled", () => {
    expect(isSettled(status(ResourcePhase.IN_PROGRESS))).toBe(false);
    expect(isSettled(status(ResourcePhase.DELETING))).toBe(false);
    expect(isSettled(undefined)).toBe(false);
    expect(isInFlight(status(ResourcePhase.IN_PROGRESS))).toBe(true);
  });

  it("maps phases to tones", () => {
    expect(phaseTone(status(ResourcePhase.AVAILABLE))).toBe("success");
    expect(phaseTone(status(ResourcePhase.FAILED))).toBe("destructive");
    expect(phaseTone(status(ResourcePhase.IN_PROGRESS))).toBe("info");
    expect(phaseTone(status(ResourcePhase.STOPPED))).toBe("neutral");
    expect(phaseTone(status(ResourcePhase.DELETING))).toBe("muted");
    expect(phaseTone(status(ResourcePhase.DELETED))).toBe("muted");
    expect(phaseTone(undefined)).toBe("neutral");
  });

  it("joins the reason and the message", () => {
    expect(statusDetail(status(ResourcePhase.FAILED, "QuotaExceeded", "cpu"))).toBe("QuotaExceeded: cpu");
    expect(statusDetail(status(ResourcePhase.FAILED, "QuotaExceeded"))).toBe("QuotaExceeded");
    expect(statusDetail(undefined)).toBe("");
  });

  // Mirrors sdk/go/status.Blocked: only the user's own change moves these forward.
  it("is blocked when in progress on a reason only the user can fix", () => {
    for (const reason of ["NonRootRequired", "ImagePullFailed", "ReadinessProbeFailed", "OutOfMemory", "CrashLoop"]) {
      expect(isBlocked(status(ResourcePhase.IN_PROGRESS, reason))).toBe(true);
    }
  });

  it("is not blocked while rolling out, or when failed or available", () => {
    expect(isBlocked(status(ResourcePhase.IN_PROGRESS, "RollingOut"))).toBe(false);
    expect(isBlocked(status(ResourcePhase.AVAILABLE, "CrashLoop"))).toBe(false);
    expect(isBlocked(undefined)).toBe(false);
  });
});
