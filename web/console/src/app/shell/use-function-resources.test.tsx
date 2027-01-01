import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import React from "react";
import { describe, expect, it, vi } from "vitest";
import { useFunctionResources } from "./use-function-resources";

const FN_ID = "66666666-6666-4666-8666-666666666666";
const BASE = "/o/a-1/p/b-2/e/c-3/functions";

function setup(enabled: boolean, environmentId = "env-1") {
  const listFunctions = vi
    .fn()
    .mockResolvedValue({ functions: [{ functionId: FN_ID, name: "hello", settings: { displayName: "Hello" } }] });
  const apiClients = { functionAdmin: { listFunctions } } as unknown as ApiClients;
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {children}
    </QueryClientProvider>
  );
  const hook = renderHook(
    () =>
      useFunctionResources({
        apiClients,
        enabled,
        projectId: "project-1",
        environmentId,
        functionsPath: BASE,
        label: (name) => `Functions: ${name}`,
      }),
    { wrapper },
  );
  return { listFunctions, ...hook };
}

describe("useFunctionResources", () => {
  it("turns the environment's functions into palette entries that open their detail page", async () => {
    const { result } = setup(true);

    await waitFor(() => expect(result.current).toHaveLength(1));
    expect(result.current[0]).toEqual({
      id: `function:${FN_ID}`,
      label: "Functions: Hello",
      keywords: ["Hello", "function"],
      to: `${BASE}/Hello-${FN_ID}`,
    });
  });

  it("does not load anything until the palette is opened", () => {
    const { listFunctions, result } = setup(false);

    expect(result.current).toEqual([]);
    expect(listFunctions).not.toHaveBeenCalled();
  });

  it("does not load outside an environment", () => {
    const { listFunctions, result } = setup(true, "");

    expect(result.current).toEqual([]);
    expect(listFunctions).not.toHaveBeenCalled();
  });
});
