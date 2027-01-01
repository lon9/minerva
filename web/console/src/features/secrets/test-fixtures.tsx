import { type ApiClients, type Secret, type SecretVersion, SecretVersionState } from "@minerva/api-client";
import { Route, Routes } from "react-router-dom";
import { vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { SecretRoutes } from "./secret-routes";

export const PROJECT_ID = "project-1";
export const SECRET_ID = "sec-abcdefghij";
export const SECRETS_ROUTE = "/o/acme-o1/p/web-p1/secrets";
export const SECRET_ROUTE = `${SECRETS_ROUTE}/db-password-${SECRET_ID}`;
export const target = { projectId: PROJECT_ID, secretId: SECRET_ID };

export function secret(overrides: Partial<Secret> = {}): Secret {
  return { secretId: SECRET_ID, projectId: PROJECT_ID, name: "db-password", description: "", ...overrides } as Secret;
}

export function version(n: number, state = SecretVersionState.ENABLED): SecretVersion {
  return { secretId: SECRET_ID, projectId: PROJECT_ID, version: n, state } as SecretVersion;
}

export function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    secretAdmin: {
      listSecrets: vi.fn().mockResolvedValue({ secrets: [secret()], nextPageToken: "" }),
      getSecret: vi.fn().mockResolvedValue(secret()),
      createSecret: vi.fn().mockResolvedValue(secret()),
      deleteSecret: vi.fn().mockResolvedValue(secret()),
      restoreSecret: vi.fn().mockResolvedValue(secret()),
      listSecretVersions: vi.fn().mockResolvedValue({ versions: [version(2), version(1)], nextPageToken: "" }),
      addSecretVersion: vi.fn().mockResolvedValue(version(3)),
      enableSecretVersion: vi.fn().mockResolvedValue(version(1)),
      disableSecretVersion: vi.fn().mockResolvedValue(version(2, SecretVersionState.DISABLED)),
      destroySecretVersion: vi.fn().mockResolvedValue(version(2, SecretVersionState.DESTROYED)),
      accessSecretVersion: vi.fn().mockResolvedValue({ data: new TextEncoder().encode("s3cret-value"), version: 2 }),
      ...overrides,
    },
  } as unknown as ApiClients;
}

/** Renders the Secret routes as the app mounts them under `/p/:project/secrets/*`. */
export function renderSecrets(apiClients: ApiClients, route: string = SECRETS_ROUTE): ApiClients {
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId="">
      <Routes>
        <Route path="/o/:org/p/:project/secrets/*" element={<SecretRoutes apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
  return apiClients;
}
