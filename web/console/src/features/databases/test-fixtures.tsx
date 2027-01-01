import { type ApiClients, type Database, DatabasePlan, ResourcePhase } from "@minerva/api-client";
import { Route, Routes } from "react-router-dom";
import { vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { DatabaseRoutes } from "./database-routes";

export const PROJECT_ID = "project-1";
export const ENV_ID = "33333333-3333-4333-8333-333333333333";
export const DB_ID = "88888888-8888-4888-8888-888888888888";
export const DB_PARAM = `main-${DB_ID}`;
export const ENV_PARAM = `production-${ENV_ID}`;
export const DATABASES_ROUTE = `/o/acme-o1/p/web-p1/e/${ENV_PARAM}/databases`;
export const DB_ROUTE = `${DATABASES_ROUTE}/${DB_PARAM}`;

export const scope = { projectId: PROJECT_ID, environmentId: ENV_ID };
export const target = { ...scope, databaseId: DB_ID };

export function database(overrides: Partial<Database> = {}): Database {
  return {
    databaseId: DB_ID,
    etag: "etag-1",
    projectId: PROJECT_ID,
    environmentId: ENV_ID,
    name: "main",
    displayName: "main",
    version: "17",
    plan: DatabasePlan.SMALL,
    storageGb: 20,
    highAvailability: false,
    suspended: false,
    deletionProtection: false,
    extensions: [],
    status: {
      phase: ResourcePhase.AVAILABLE,
      reason: "",
      message: "",
      endpoint: { host: "db-1-rw", port: 5432 },
      readyInstances: 1,
    },
    ...overrides,
  } as Database;
}

export const backupCompleted = {
  backupId: "b-1",
  status: { phase: ResourcePhase.AVAILABLE, reason: "Completed", message: "" },
  manual: true,
  startTime: { seconds: 1760000000n, nanos: 0 },
};
export const backupFailed = {
  backupId: "b-2",
  status: { phase: ResourcePhase.FAILED, reason: "Failed", message: "s3 down" },
  manual: false,
};

export function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    databaseAdmin: {
      getLimits: vi.fn().mockResolvedValue({
        limits: [
          { resource: "databases", limit: 10, used: 2 },
          { resource: "database_storage_gb", limit: 500, used: 40 },
        ],
      }),
      listDatabases: vi.fn().mockResolvedValue({ databases: [database()], nextPageToken: "" }),
      getDatabase: vi.fn().mockResolvedValue(database()),
      createDatabase: vi.fn().mockResolvedValue(database()),
      updateDatabase: vi.fn().mockResolvedValue(database()),
      deleteDatabase: vi.fn().mockResolvedValue({ referencingConfigRevisions: [] }),
      stopDatabase: vi.fn().mockResolvedValue(database({ suspended: true })),
      startDatabase: vi.fn().mockResolvedValue(database()),
      getConnectionInfo: vi.fn().mockResolvedValue({
        host: "db-1-rw",
        port: 5432,
        dbname: "app",
        user: "app",
        caCert: "-----BEGIN CERTIFICATE-----",
        uri: "postgresql://app@db-1-rw:5432/app?sslmode=verify-full",
      }),
      readDatabaseCredentials: vi
        .fn()
        .mockResolvedValue({ user: "app", password: "s3cret-pw", uri: "postgresql://app:s3cret-pw@db-1-rw:5432/app" }),
      rotateDatabaseCredentials: vi.fn().mockResolvedValue({ referencingConfigRevisions: [] }),
      listBackups: vi.fn().mockResolvedValue({ backups: [backupCompleted, backupFailed], nextPageToken: "" }),
      triggerBackup: vi.fn().mockResolvedValue({
        backupId: "b-3",
        status: { phase: ResourcePhase.IN_PROGRESS, reason: "Pending", message: "" },
        manual: true,
      }),
      getUsage: vi.fn().mockResolvedValue({
        storageProvisionedGb: 20,
        storageUsedBytes: 5n * 1024n * 1024n * 1024n,
        connections: 7,
        sampleTime: { seconds: 1760000100n, nanos: 0 },
        lastSuccessfulBackupTime: { seconds: 1760000000n, nanos: 0 },
      }),
      listRestorePoints: vi.fn().mockResolvedValue({
        earliestRecoveryTime: { seconds: 1759000000n, nanos: 0 },
        lastSuccessfulBackupTime: { seconds: 1760000000n, nanos: 0 },
      }),
      ...overrides,
    },
  } as unknown as ApiClients;
}

/** Renders the Databases routes at a scoped URL, as the app mounts them under `/e/:env/databases/*`. */
export function renderDatabases(apiClients: ApiClients, route: string = DATABASES_ROUTE): ApiClients {
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
      <Routes>
        <Route path="/o/:org/p/:project/e/:env/databases/*" element={<DatabaseRoutes apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
  return apiClients;
}
