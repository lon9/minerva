import { describe, expect, it } from "vitest";
import { nameWithShortId, shortId } from "./short-id";

describe("shortId", () => {
  it("keeps the first 8 characters of a UUID", () => {
    expect(shortId("33333333-3333-4333-8333-333333333333")).toBe("33333333");
  });

  it("leaves an id shorter than 8 characters unchanged", () => {
    expect(shortId("p1")).toBe("p1");
  });
});

describe("nameWithShortId", () => {
  it("appends the short id in parentheses", () => {
    expect(nameWithShortId("production", "abcdef12-0000-4000-8000-000000000000")).toBe("production (abcdef12)");
  });
});
