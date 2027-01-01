import { describe, expect, it } from "vitest";
import { bucketFolderPath, bucketPath, prefixFromSplat, prefixPath } from "./object-path";

describe("object-path", () => {
  it("encodes a bucket name as one path segment", () => {
    expect(bucketPath("my bucket")).toBe("my%20bucket");
  });

  it("keeps slashes between folder segments and encodes each segment", () => {
    expect(prefixPath("docs/my 2026/")).toBe("docs/my%202026");
  });

  it("builds the bucket route for a folder, and for the root", () => {
    expect(bucketFolderPath("assets", "docs/2026/")).toBe("assets/docs/2026");
    expect(bucketFolderPath("assets", "")).toBe("assets");
  });

  it.each([
    [undefined, ""],
    ["", ""],
    ["docs", "docs/"],
    ["docs/2026", "docs/2026/"],
    ["docs//2026/", "docs/2026/"],
  ])("turns the splat %j into the S3 prefix %j", (splat, expected) => {
    expect(prefixFromSplat(splat)).toBe(expected);
  });
});
