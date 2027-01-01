import type { ApiClients } from "@minerva/api-client";
import { vi } from "vitest";
import { withDerivedStatus } from "../../test/status-fixtures";

export const PROJECT_ID = "project-1";
export const ENV_ID = "33333333-3333-4333-8333-333333333333";
export const APP_ID = "44444444-4444-4444-8444-444444444444";
export const APP_PARAM = `web-${APP_ID}`;
export const ENV_PARAM = `production-${ENV_ID}`;
export const APPS_ROUTE = `/o/acme-o1/p/web-p1/e/${ENV_PARAM}/applications`;

export function application(overrides: Record<string, unknown> = {}) {
  return withDerivedStatus({
    applicationId: APP_ID,
    etag: "etag-1",
    projectId: PROJECT_ID,
    environmentId: ENV_ID,
    displayName: "web",
    readyReplicas: 2,
    suspended: false,
    hostname: "web-abc123.apps.example.com",
    accessAuth: 1,
    volumes: [],
    activeReleaseRef: "",
    currentReleaseRef: "",
    conditions: [{ type: "Ready", status: "True" }],
    ...overrides,
  } as { conditions?: { type: string; status: string }[]; suspended?: boolean });
}

/** Both Application RPC sets and the clients the settings/observability tabs reach for. */
export function createMockApiClients(overrides: Record<string, Record<string, unknown>> = {}): ApiClients {
  return {
    applicationAdmin: {
      listApplications: vi.fn().mockResolvedValue({ applications: [application()] }),
      getApplication: vi.fn().mockResolvedValue(application()),
      createApplication: vi.fn().mockResolvedValue(application()),
      updateApplication: vi.fn().mockResolvedValue(application()),
      suspendApplication: vi.fn().mockResolvedValue(application({ suspended: true })),
      resumeApplication: vi.fn().mockResolvedValue(application()),
      deleteApplication: vi.fn().mockResolvedValue({}),
      rotateWebhookSecret: vi.fn(),
      setAutoActivate: vi.fn(),
      getAutoActivate: vi.fn().mockResolvedValue({ autoActivate: false }),
      ...overrides.applicationAdmin,
    },
    volumeAdmin: {
      listVolumes: vi.fn().mockResolvedValue({
        volumes: [{ volumeId: "vol-1", name: "uploads", sizeGb: 5 }],
      }),
      ...overrides.volumeAdmin,
    },
    gitCredentialAdmin: {
      listGitCredentials: vi.fn().mockResolvedValue({
        gitCredentials: [{ gitCredentialId: "deploy-key", displayName: "deploy key", type: 2, host: "github.com" }],
      }),
      ...overrides.gitCredentialAdmin,
    },
    workloadObs: {
      getWorkloadLogs: vi.fn().mockImplementation(() => ({ async *[Symbol.asyncIterator]() {} })),
      getWorkloadMetrics: vi.fn().mockResolvedValue({ points: [] }),
      ...overrides.workloadObs,
    },
    releaseAdmin: {
      listReleases: vi.fn().mockResolvedValue({ releases: [] }),
      promoteRelease: vi.fn(),
      rollbackRelease: vi.fn(),
      ...overrides.releaseAdmin,
    },
    buildAdmin: {
      listBuilds: vi.fn().mockResolvedValue({ builds: [] }),
      ...overrides.buildAdmin,
    },
    routing: {
      listCustomDomains: vi.fn().mockResolvedValue({ customDomains: [] }),
      ...overrides.routing,
    },
  } as unknown as ApiClients;
}
