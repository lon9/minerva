import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import React from "react";
import { describe, expect, it, vi } from "vitest";
import { useProjectResources } from "./use-project-resources";

const TOPIC_ID = "77777777-7777-4777-8777-777777777777";
const SA_ID = "88888888-8888-4888-8888-888888888888";
const BASE = "/o/a-1/p/b-2";

const paths = (sub: string): string => `${BASE}/${sub}`;
const labels = {
  repository: (name: string) => `Repositories: ${name}`,
  bucket: (name: string) => `Buckets: ${name}`,
  topic: (name: string) => `Pub/Sub: ${name}`,
  serviceAccount: (name: string) => `Service Accounts: ${name}`,
};

function setup(
  enabled: boolean,
  overrides: Partial<Record<string, ReturnType<typeof vi.fn>>> = {},
  projectId = "project-1",
) {
  const listRepositories = overrides.listRepositories ?? vi.fn().mockResolvedValue({ repositories: ["team/web"] });
  const listBuckets = overrides.listBuckets ?? vi.fn().mockResolvedValue({ buckets: [{ name: "assets" }] });
  const listTopics =
    overrides.listTopics ??
    vi.fn().mockResolvedValue({ topics: [{ topicId: TOPIC_ID, name: "orders" }], nextPageToken: "" });
  const listServiceAccounts =
    overrides.listServiceAccounts ??
    vi.fn().mockResolvedValue({ serviceAccounts: [{ serviceAccountId: SA_ID, name: "deployer" }] });
  const apiClients = {
    registryAdmin: { listRepositories },
    storageAdmin: { listBuckets },
    pubsub: { listTopics },
    iamAdmin: { listServiceAccounts },
  } as unknown as ApiClients;
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {children}
    </QueryClientProvider>
  );
  const hook = renderHook(() => useProjectResources({ apiClients, enabled, projectId, paths, labels }), { wrapper });
  return { listRepositories, listBuckets, listTopics, listServiceAccounts, ...hook };
}

describe("useProjectResources", () => {
  it("turns the project's repositories, buckets, topics and service accounts into palette entries", async () => {
    const { result } = setup(true);

    await waitFor(() => expect(result.current).toHaveLength(4));
    expect(result.current).toEqual(
      expect.arrayContaining([
        {
          id: "repository:team/web",
          label: "Repositories: team/web",
          keywords: ["team/web", "repository"],
          to: `${BASE}/registry/team/web`,
        },
        { id: "bucket:assets", label: "Buckets: assets", keywords: ["assets", "bucket"], to: `${BASE}/storage/assets` },
        {
          id: `topic:${TOPIC_ID}`,
          label: "Pub/Sub: orders",
          keywords: ["orders", "topic"],
          to: `${BASE}/pubsub/topics/orders-${TOPIC_ID}`,
        },
        {
          id: `service-account:${SA_ID}`,
          label: "Service Accounts: deployer",
          keywords: ["deployer", "service account"],
          to: `${BASE}/iam/service-accounts/deployer-${SA_ID}`,
        },
      ]),
    );
  });

  it("does not load anything until the palette is opened", () => {
    const { result, listRepositories, listBuckets, listTopics, listServiceAccounts } = setup(false);

    expect(result.current).toEqual([]);
    for (const list of [listRepositories, listBuckets, listTopics, listServiceAccounts]) {
      expect(list).not.toHaveBeenCalled();
    }
  });

  it("does not load outside a project", () => {
    const { result, listBuckets } = setup(true, {}, "");

    expect(result.current).toEqual([]);
    expect(listBuckets).not.toHaveBeenCalled();
  });

  it("still offers the other kinds when one service is off for the project", async () => {
    const off = vi.fn().mockRejectedValue(new ConnectError("not enabled", Code.FailedPrecondition));
    const { result } = setup(true, { listBuckets: off });

    await waitFor(() => expect(result.current).toHaveLength(3));
    expect(result.current.map((r) => r.id)).not.toContain("bucket:assets");
  });
});
