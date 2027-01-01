import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import React from "react";
import { describe, expect, it, vi } from "vitest";
import { useApplicationResources } from "./use-application-resources";

const APP_ID = "44444444-4444-4444-8444-444444444444";
const BASE = "/o/a-1/p/b-2/e/c-3/applications";

function setup(enabled: boolean, environmentId = "env-1") {
  const listApplications = vi.fn().mockResolvedValue({ applications: [{ applicationId: APP_ID, displayName: "web" }] });
  const apiClients = { applicationAdmin: { listApplications } } as unknown as ApiClients;
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {children}
    </QueryClientProvider>
  );
  const hook = renderHook(
    () =>
      useApplicationResources({
        apiClients,
        enabled,
        projectId: "project-1",
        environmentId,
        applicationsPath: BASE,
        label: (name) => `Applications: ${name}`,
      }),
    { wrapper },
  );
  return { listApplications, ...hook };
}

describe("useApplicationResources", () => {
  it("turns the environment's applications into palette entries that open their detail page", async () => {
    const { result } = setup(true);

    await waitFor(() => expect(result.current).toHaveLength(1));
    expect(result.current[0]).toEqual({
      id: `application:${APP_ID}`,
      label: "Applications: web",
      keywords: ["web", "application"],
      to: `${BASE}/web-${APP_ID}`,
    });
  });

  it("does not load anything until the palette is opened", () => {
    const { listApplications, result } = setup(false);

    expect(result.current).toEqual([]);
    expect(listApplications).not.toHaveBeenCalled();
  });

  it("does not load outside an environment", () => {
    const { listApplications, result } = setup(true, "");

    expect(result.current).toEqual([]);
    expect(listApplications).not.toHaveBeenCalled();
  });
});
