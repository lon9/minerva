import { describe, expect, it } from "vitest";
import { convertQuantity } from "./usage-units";

describe("convertQuantity", () => {
  it("converts core_seconds to core-hours", () => {
    expect(convertQuantity("core_seconds", "7200")).toEqual({ value: 2, unit: "core-hours" });
  });

  it("converts byte_seconds to GiB-hours", () => {
    const oneThousandGibHours = "3865470566400000";
    expect(convertQuantity("byte_seconds", oneThousandGibHours)).toEqual({ value: 1000, unit: "GiB-hours" });
  });

  it("converts seconds to minutes", () => {
    expect(convertQuantity("seconds", "90")).toEqual({ value: 1.5, unit: "minutes" });
  });

  it("keeps the base unit when it has no conversion", () => {
    expect(convertQuantity("widgets", "5")).toEqual({ value: 5, unit: "widgets" });
  });
});
