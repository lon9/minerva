import { type ApiClients, KVEvictionPolicy, KVPlan, type KVStore, ResourcePhase } from "@minerva/api-client";
import { Route, Routes } from "react-router-dom";
import { vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { KVRoutes } from "./kv-routes";

export const PROJECT_ID = "project-1";
export const ENV_ID = "33333333-3333-4333-8333-333333333333";
export const KV_ID = "99999999-9999-4999-8999-999999999999";
export const KV_PARAM = `cache-${KV_ID}`;
export const ENV_PARAM = `production-${ENV_ID}`;
export const KV_ROUTE = `/o/acme-o1/p/web-p1/e/${ENV_PARAM}/kv`;
export const STORE_ROUTE = `${KV_ROUTE}/${KV_PARAM}`;

export const scope = { projectId: PROJECT_ID, environmentId: ENV_ID };
export const target = { ...scope, kvStoreId: KV_ID };

export function kvStore(overrides: Partial<KVStore> = {}): KVStore {
  return {
    kvStoreId: KV_ID,
    etag: "etag-1",
    projectId: PROJECT_ID,
    environmentId: ENV_ID,
    name: "cache",
    displayName: "cache",
    plan: KVPlan.KV_PLAN_SMALL,
    evictionPolicy: KVEvictionPolicy.KV_EVICTION_POLICY_ALLKEYS_LRU,
    suspended: false,
    status: {
      phase: ResourcePhase.AVAILABLE,
      reason: "",
      message: "",
      endpoint: { host: "kv-1", port: 6379 },
    },
    ...overrides,
  } as KVStore;
}

export function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    kvAdmin: {
      listKVStores: vi.fn().mockResolvedValue({ kvStores: [kvStore()], nextPageToken: "" }),
      getKVStore: vi.fn().mockResolvedValue(kvStore()),
      createKVStore: vi.fn().mockResolvedValue(kvStore()),
      updateKVStore: vi.fn().mockResolvedValue(kvStore()),
      deleteKVStore: vi.fn().mockResolvedValue({ referencingConfigRevisions: [] }),
      stopKVStore: vi.fn().mockResolvedValue(kvStore({ suspended: true })),
      startKVStore: vi.fn().mockResolvedValue(kvStore()),
      getConnectionInfo: vi.fn().mockResolvedValue({
        host: "kv-1",
        port: 6379,
        user: "app",
        caCert: "-----BEGIN CERTIFICATE-----",
        uri: "rediss://app@kv-1:6379",
      }),
      readKVCredentials: vi
        .fn()
        .mockResolvedValue({ user: "app", password: "s3cret-pw", uri: "rediss://app:s3cret-pw@kv-1:6379" }),
      rotateKVCredentials: vi.fn().mockResolvedValue({ referencingConfigRevisions: [] }),
      ...overrides,
    },
  } as unknown as ApiClients;
}

/** Renders the KV routes at a scoped URL, as the app mounts them under `/e/:env/kv/*`. */
export function renderKV(apiClients: ApiClients, route: string = KV_ROUTE): ApiClients {
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
      <Routes>
        <Route path="/o/:org/p/:project/e/:env/kv/*" element={<KVRoutes apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
  return apiClients;
}
