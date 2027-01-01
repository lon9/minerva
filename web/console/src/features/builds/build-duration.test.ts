import { describe, expect, it } from "vitest";
import { formatDuration } from "./build-duration";

describe("formatDuration", () => {
  it.each([
    [0, "0s"],
    [42, "42s"],
    [125, "2m 05s"],
    [3780, "1h 03m"],
    [-1, ""],
    [Number.NaN, ""],
  ])("formats %s as %j", (input, expected) => {
    expect(formatDuration(input)).toBe(expected);
  });
});
