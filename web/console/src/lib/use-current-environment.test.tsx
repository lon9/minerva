import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "./current-project-context";
import { useCurrentEnvironment } from "./use-current-environment";

const ENVIRONMENTS = [
  { environmentId: "env-1", projectId: "project-1", name: "production" },
  { environmentId: "env-2", projectId: "project-1", name: "staging" },
];

function setup(providerProps: { projectId: string; environmentId?: string }) {
  const listEnvironments = vi.fn().mockResolvedValue({ environments: ENVIRONMENTS });
  const apiClients = { projectAdmin: { listEnvironments } } as unknown as ApiClients;
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={queryClient}>
      <CurrentProjectProvider {...providerProps}>{children}</CurrentProjectProvider>
    </QueryClientProvider>
  );
  return { ...renderHook(() => useCurrentEnvironment(apiClients), { wrapper }), listEnvironments };
}

describe("useCurrentEnvironment", () => {
  it("reports the environment the URL selected, even before the list has loaded", () => {
    const { result } = setup({ projectId: "project-1", environmentId: "env-2" });

    expect(result.current.environmentId).toBe("env-2");
    expect(result.current.isLoaded).toBe(false);
  });

  it("lists the project's environments", async () => {
    const { result, listEnvironments } = setup({ projectId: "project-1", environmentId: "env-2" });

    await waitFor(() => expect(result.current.isLoaded).toBe(true));
    expect(result.current.environments).toEqual(ENVIRONMENTS);
    expect(listEnvironments).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("leaves the environment empty outside an environment route, rather than guessing the first", async () => {
    const { result } = setup({ projectId: "project-1" });

    await waitFor(() => expect(result.current.isLoaded).toBe(true));
    expect(result.current.environmentId).toBe("");
  });

  it("does not query without a project", () => {
    const { result, listEnvironments } = setup({ projectId: "" });

    expect(result.current.environments).toEqual([]);
    expect(listEnvironments).not.toHaveBeenCalled();
  });
});
