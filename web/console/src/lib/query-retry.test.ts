import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { shouldRetryQuery } from "./query-retry";

describe("shouldRetryQuery", () => {
  it.each([Code.PermissionDenied, Code.Unauthenticated, Code.NotFound, Code.InvalidArgument, Code.FailedPrecondition])(
    "does not retry a %s response, which a retry cannot change",
    (code) => {
      expect(shouldRetryQuery(0, new ConnectError("no", code))).toBe(false);
    },
  );

  it("retries an unavailable backend a bounded number of times", () => {
    const error = new ConnectError("down", Code.Unavailable);
    expect(shouldRetryQuery(0, error)).toBe(true);
    expect(shouldRetryQuery(1, error)).toBe(true);
    expect(shouldRetryQuery(2, error)).toBe(false);
  });

  it("retries a network failure that is not a Connect error", () => {
    expect(shouldRetryQuery(0, new TypeError("Failed to fetch"))).toBe(true);
  });
});
