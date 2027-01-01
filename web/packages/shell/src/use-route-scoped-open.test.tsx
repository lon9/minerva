import { act, renderHook } from "@testing-library/react";
import type * as React from "react";
import { MemoryRouter, useNavigate } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { useRouteScopedOpen } from "./use-route-scoped-open";

function wrapper({ children }: { children: React.ReactNode }): React.ReactElement {
  return <MemoryRouter initialEntries={["/a"]}>{children}</MemoryRouter>;
}

function useHarness() {
  return { scoped: useRouteScopedOpen(), navigate: useNavigate() };
}

describe("useRouteScopedOpen", () => {
  it("starts closed", () => {
    const { result } = renderHook(() => useHarness(), { wrapper });

    expect(result.current.scoped[0]).toBe(false);
  });

  it("stays open until it is closed on the same route", () => {
    const { result } = renderHook(() => useHarness(), { wrapper });

    act(() => result.current.scoped[1](true));
    expect(result.current.scoped[0]).toBe(true);

    act(() => result.current.scoped[1](false));
    expect(result.current.scoped[0]).toBe(false);
  });

  it("closes when the route changes", () => {
    const { result } = renderHook(() => useHarness(), { wrapper });
    act(() => result.current.scoped[1](true));

    act(() => result.current.navigate("/b"));

    expect(result.current.scoped[0]).toBe(false);
  });

  it("does not reopen when navigating back to the route it was opened on", () => {
    const { result } = renderHook(() => useHarness(), { wrapper });
    act(() => result.current.scoped[1](true));
    act(() => result.current.navigate("/b"));

    act(() => result.current.navigate("/a"));

    expect(result.current.scoped[0]).toBe(false);
  });
});
