import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useStableByKey } from "./use-stable-by-key";

describe("useStableByKey", () => {
  it("returns the first value on the first render", () => {
    const first = [1];

    const { result } = renderHook(() => useStableByKey(first, "a"));

    expect(result.current).toBe(first);
  });

  it("keeps the same reference while the key is unchanged, even for a new equal value", () => {
    const first = [1];
    const { result, rerender } = renderHook(({ value, key }) => useStableByKey(value, key), {
      initialProps: { value: first, key: "a" },
    });

    rerender({ value: [1], key: "a" });

    expect(result.current).toBe(first);
  });

  it("adopts the new value when the key changes", () => {
    const next = [2];
    const { result, rerender } = renderHook(({ value, key }) => useStableByKey(value, key), {
      initialProps: { value: [1], key: "a" },
    });

    rerender({ value: next, key: "b" });

    expect(result.current).toBe(next);
  });
});
