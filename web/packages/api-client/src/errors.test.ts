import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { getErrorMessage, getTraceId, isPermissionDenied } from "./errors.js";

describe("getErrorMessage", () => {
  it("returns a friendly message for permission_denied ConnectErrors instead of the raw server message", () => {
    const error = new ConnectError("principal lacks iam.roles.create", Code.PermissionDenied);

    const message = getErrorMessage(error, "Failed to create role");

    expect(message).not.toContain("principal lacks");
    expect(message.toLowerCase()).toContain("permission");
  });

  it("returns the raw message for non-permission ConnectErrors", () => {
    const error = new ConnectError("role not found", Code.NotFound);

    expect(getErrorMessage(error, "Failed to update role")).toBe("role not found");
  });

  it("returns the message for a plain Error", () => {
    const error = new Error("network offline");

    expect(getErrorMessage(error, "Failed to update role")).toBe("network offline");
  });

  it("returns the fallback for a non-Error thrown value", () => {
    expect(getErrorMessage("boom", "Failed to update role")).toBe("Failed to update role");
  });
});

describe("isPermissionDenied", () => {
  it("is true only for a permission_denied ConnectError", () => {
    expect(isPermissionDenied(new ConnectError("no", Code.PermissionDenied))).toBe(true);
    expect(isPermissionDenied(new ConnectError("no", Code.Unavailable))).toBe(false);
    expect(isPermissionDenied(new Error("no"))).toBe(false);
  });
});

describe("getTraceId", () => {
  it("extracts the trace id from an internal error message", () => {
    const err = new ConnectError("project: internal error (trace_id=0102030405060708090a0b0c0d0e0f10)", Code.Internal);
    expect(getTraceId(err)).toBe("0102030405060708090a0b0c0d0e0f10");
  });

  it("returns undefined when the message has no trace id", () => {
    expect(getTraceId(new ConnectError("project: internal error", Code.Internal))).toBeUndefined();
    expect(getTraceId(new Error("x"))).toBeUndefined();
  });
});
