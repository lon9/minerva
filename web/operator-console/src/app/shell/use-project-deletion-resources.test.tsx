import type { OperatorApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import React from "react";
import { describe, expect, it, vi } from "vitest";
import { useProjectDeletionResources } from "./use-project-deletion-resources";

const PROJECT_ID = "11111111-1111-4111-8111-111111111111";

function setup(enabled: boolean) {
  const listProjectDeletions = vi.fn().mockResolvedValue({ deletions: [{ projectId: PROJECT_ID, name: "web" }] });
  const apiClients = { projectPlatformAdmin: { listProjectDeletions } } as unknown as OperatorApiClients;
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {children}
    </QueryClientProvider>
  );
  const hook = renderHook(
    () => useProjectDeletionResources({ apiClients, enabled, label: (name) => `Project Deletions: ${name}` }),
    { wrapper },
  );
  return { listProjectDeletions, ...hook };
}

describe("useProjectDeletionResources", () => {
  it("turns the Projects on their way out into palette entries that open their detail page", async () => {
    const { result } = setup(true);

    await waitFor(() => expect(result.current).toHaveLength(1));
    expect(result.current[0]).toEqual({
      id: `project-deletion:${PROJECT_ID}`,
      label: "Project Deletions: web",
      keywords: ["web", "project"],
      to: `/project-deletions/${PROJECT_ID}`,
    });
  });

  it("does not load anything until the palette is opened", () => {
    const { listProjectDeletions, result } = setup(false);

    expect(result.current).toEqual([]);
    expect(listProjectDeletions).not.toHaveBeenCalled();
  });
});
