import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useCursorPages } from "./use-cursor-pages";

describe("useCursorPages", () => {
  it("starts on the first page with nowhere to go back to", () => {
    const { result } = renderHook(() => useCursorPages("all"));

    expect(result.current.token).toBe("");
    expect(result.current.canGoBack).toBe(false);
  });

  it("walks forward with the server's cursors and back again", () => {
    const { result } = renderHook(() => useCursorPages("all"));

    act(() => result.current.goNext("tok-2"));
    act(() => result.current.goNext("tok-3"));
    expect(result.current.token).toBe("tok-3");

    act(() => result.current.goPrevious());
    expect(result.current.token).toBe("tok-2");
    act(() => result.current.goPrevious());
    expect(result.current.token).toBe("");
    expect(result.current.canGoBack).toBe(false);
  });

  it("ignores an empty next cursor", () => {
    const { result } = renderHook(() => useCursorPages("all"));

    act(() => result.current.goNext(""));

    expect(result.current.canGoBack).toBe(false);
  });

  it("starts over from the first page when the filter changes", () => {
    const { result, rerender } = renderHook(({ key }) => useCursorPages(key), { initialProps: { key: "a" } });
    act(() => result.current.goNext("tok-2"));

    rerender({ key: "b" });

    expect(result.current.token).toBe("");
    expect(result.current.canGoBack).toBe(false);
  });
});
