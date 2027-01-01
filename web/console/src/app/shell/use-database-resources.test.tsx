import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import React from "react";
import { describe, expect, it, vi } from "vitest";
import { useDatabaseResources } from "./use-database-resources";

const DB_ID = "66666666-6666-4666-8666-666666666666";
const BASE = "/o/a-1/p/b-2/e/c-3/databases";

function setup(enabled: boolean, environmentId = "env-1") {
  const listDatabases = vi.fn().mockResolvedValue({ databases: [{ databaseId: DB_ID, displayName: "Hello" }] });
  const apiClients = { databaseAdmin: { listDatabases } } as unknown as ApiClients;
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {children}
    </QueryClientProvider>
  );
  const hook = renderHook(
    () =>
      useDatabaseResources({
        apiClients,
        enabled,
        projectId: "project-1",
        environmentId,
        databasesPath: BASE,
        label: (name) => `Databases: ${name}`,
      }),
    { wrapper },
  );
  return { listDatabases, ...hook };
}

describe("useDatabaseResources", () => {
  it("turns the environment's databases into palette entries that open their detail page", async () => {
    const { result } = setup(true);

    await waitFor(() => expect(result.current).toHaveLength(1));
    expect(result.current[0]).toEqual({
      id: `database:${DB_ID}`,
      label: "Databases: Hello",
      keywords: ["Hello", "database"],
      to: `${BASE}/Hello-${DB_ID}`,
    });
  });

  it("does not load anything until the palette is opened", () => {
    const { listDatabases, result } = setup(false);

    expect(result.current).toEqual([]);
    expect(listDatabases).not.toHaveBeenCalled();
  });

  it("does not load outside an environment", () => {
    const { listDatabases, result } = setup(true, "");

    expect(result.current).toEqual([]);
    expect(listDatabases).not.toHaveBeenCalled();
  });
});
