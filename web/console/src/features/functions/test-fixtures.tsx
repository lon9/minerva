import { type ApiClients, FunctionAuth } from "@minerva/api-client";
import { Route, Routes } from "react-router-dom";
import { vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { withDerivedStatus } from "../../test/status-fixtures";
import { FunctionRoutes } from "./function-routes";

export const PROJECT_ID = "project-1";
export const ENV_ID = "33333333-3333-4333-8333-333333333333";
export const FN_ID = "66666666-6666-4666-8666-666666666666";
export const FN_PARAM = `Hello-${FN_ID}`;
export const ENV_PARAM = `production-${ENV_ID}`;
export const FUNCTIONS_ROUTE = `/o/acme-o1/p/web-p1/e/${ENV_PARAM}/functions`;
export const FN_ROUTE = `${FUNCTIONS_ROUTE}/${FN_PARAM}`;

export const TRIGGER_PUBSUB = 1;

export function fn(overrides: Record<string, unknown> = {}) {
  return withDerivedStatus(
    {
      functionId: FN_ID,
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
      name: "hello",
      hostname: "hello.apps.example.com",
      activeVersionRef: "fnv-2",
      currentVersionRef: "fnv-2",
      settings: { displayName: "Hello", invocationAuth: FunctionAuth.IAM },
      conditions: [{ type: "Ready", status: "True" }],
      triggerStatuses: [],
      ...overrides,
    },
    { functionResource: true },
  );
}

/** A function whose settings carry the given fields on top of the defaults. */
export function fnWithSettings(settings: Record<string, unknown>, overrides: Record<string, unknown> = {}) {
  return fn({ settings: { displayName: "Hello", invocationAuth: FunctionAuth.IAM, ...settings }, ...overrides });
}

export function createMockApiClients(overrides: Record<string, Record<string, unknown>> = {}): ApiClients {
  return {
    functionAdmin: {
      listFunctions: vi.fn().mockResolvedValue({ functions: [fn()], nextPageToken: "" }),
      getFunction: vi.fn().mockResolvedValue(fn()),
      createFunction: vi.fn().mockResolvedValue(fn()),
      deleteFunction: vi.fn().mockResolvedValue({}),
      updateFunction: vi.fn().mockResolvedValue(fn()),
      listFunctionVersions: vi.fn().mockResolvedValue({ versions: [], nextPageToken: "" }),
      activateFunctionVersion: vi.fn().mockResolvedValue({}),
      deployFunction: vi.fn().mockResolvedValue({ buildId: "b-1", functionVersionId: "" }),
      invokeFunction: vi.fn(),
      ...overrides.functionAdmin,
    },
    buildAdmin: {
      getBuild: vi.fn().mockResolvedValue({
        buildId: "b-1",
        status: { phase: 1, reason: "Running", message: "" },
        conditions: [],
        logsRef: "",
      }),
      getBuildLogs: vi.fn().mockResolvedValue({ content: "step 1" }),
      ...overrides.buildAdmin,
    },
    configAdmin: {
      listConfigRevisions: vi.fn().mockResolvedValue({
        configRevisions: [{ name: "app-2", configName: "app", revision: 2 }],
      }),
      ...overrides.configAdmin,
    },
    gitCredentialAdmin: {
      listGitCredentials: vi.fn().mockResolvedValue({ gitCredentials: [] }),
      ...overrides.gitCredentialAdmin,
    },
    projectAdmin: {
      getProject: vi.fn().mockResolvedValue({ clusterArch: "amd64" }),
      ...overrides.projectAdmin,
    },
    routing: {
      listCustomDomains: vi.fn().mockResolvedValue({ customDomains: [] }),
      ...overrides.routing,
    },
  } as unknown as ApiClients;
}

/** Renders the Functions routes at a scoped URL, as the app mounts them under `/e/:env/functions/*`. */
export function renderFunctions(apiClients: ApiClients, route: string = FUNCTIONS_ROUTE): ApiClients {
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
      <Routes>
        <Route path="/o/:org/p/:project/e/:env/functions/*" element={<FunctionRoutes apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
  return apiClients;
}
