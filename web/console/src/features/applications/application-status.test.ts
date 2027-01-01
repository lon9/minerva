import type { Application } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { applicationFailure, applicationState, isProvisioning } from "./application-status";
import { application } from "./test-fixtures";

const app = (overrides: Record<string, unknown>) => application(overrides) as unknown as Application;
const cond = (type: string, status: string, reason = "", message = "") => ({ type, status, reason, message });

describe("applicationState", () => {
  it("is running when Ready is True", () => {
    expect(applicationState(app({ conditions: [cond("Ready", "True")] }))).toBe("running");
  });

  it("is failed, not provisioning, when Degraded is True (e.g. CrashLoop)", () => {
    const failed = app({
      conditions: [
        cond("Ready", "False", "CrashLoop", "container exited"),
        cond("Degraded", "True", "CrashLoop", "container exited"),
      ],
    });

    expect(applicationState(failed)).toBe("failed");
    expect(isProvisioning(failed)).toBe(false);
    expect(applicationFailure(failed)).toEqual({ reason: "CrashLoop", message: "container exited" });
  });

  it.each(["CrashLoop", "NonRootRequired", "ImagePullFailed", "ReadinessProbeFailed", "OutOfMemory"])(
    "is failed when the Release is stuck on %s without a Degraded condition (what the cluster reports)",
    (reason) => {
      const stuck = app({ conditions: [cond("Ready", "False", reason, "check the workload logs")] });

      expect(applicationState(stuck)).toBe("failed");
      expect(isProvisioning(stuck)).toBe(false);
      expect(applicationFailure(stuck)).toEqual({ reason, message: "check the workload logs" });
    },
  );

  it("is notDeployed when no Release is active, and does not keep polling", () => {
    const undeployed = app({ conditions: [cond("Ready", "False", "NoActiveRelease", "no Release is active")] });

    expect(applicationState(undeployed)).toBe("notDeployed");
    expect(isProvisioning(undeployed)).toBe(false);
  });

  it("is provisioning while Ready is False for another reason without Degraded", () => {
    const rolling = app({ conditions: [cond("Ready", "False", "RollingOut")] });

    expect(applicationState(rolling)).toBe("provisioning");
    expect(isProvisioning(rolling)).toBe(true);
  });

  it("is suspended even when not Ready", () => {
    expect(applicationState(app({ suspended: true, conditions: [cond("Ready", "False")] }))).toBe("suspended");
  });
});
