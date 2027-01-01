import { describe, expect, it } from "vitest";
import { validateSameOriginPath } from "./utils";

describe("validateSameOriginPath", () => {
  it("accepts a simple relative path starting with /", () => {
    const result = validateSameOriginPath("/iam/groups");
    expect(result).toBe("/iam/groups");
  });

  it("accepts root path /", () => {
    const result = validateSameOriginPath("/");
    expect(result).toBe("/");
  });

  it("accepts paths with query params", () => {
    const result = validateSameOriginPath("/iam/groups?tab=members");
    expect(result).toBe("/iam/groups?tab=members");
  });

  it("accepts paths with fragments", () => {
    const result = validateSameOriginPath("/iam/groups#section");
    expect(result).toBe("/iam/groups#section");
  });

  it("rejects double slashes (protocol-relative attack)", () => {
    // Double slash is protocol-relative URL attack vector
    expect(() => validateSameOriginPath("//iam/groups")).toThrow();
  });

  it("rejects absolute URLs", () => {
    expect(() => validateSameOriginPath("https://example.com/iam/groups")).toThrow();
  });

  it("rejects protocol-relative URLs", () => {
    expect(() => validateSameOriginPath("//external.com/page")).toThrow();
  });

  it("rejects data: URLs", () => {
    expect(() => validateSameOriginPath("data:text/html,<script>alert('xss')</script>")).toThrow();
  });

  it("rejects javascript: URLs", () => {
    expect(() => validateSameOriginPath("javascript:alert('xss')")).toThrow();
  });

  it("rejects empty string", () => {
    expect(() => validateSameOriginPath("")).toThrow();
  });

  it("rejects paths not starting with /", () => {
    expect(() => validateSameOriginPath("iam/groups")).toThrow();
  });
});
