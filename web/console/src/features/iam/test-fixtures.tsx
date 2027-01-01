import type { ApiClients } from "@minerva/api-client";
import { Route, Routes } from "react-router-dom";
import { vi } from "vitest";
import { CurrentOrganizationProvider } from "../../lib/current-organization-context";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { IamRoutes } from "./iam-routes";

export const PROJECT_ID = "project-1";
export const SA_ID = "33333333-3333-4333-8333-333333333333";
export const IAM_ROUTE = "/o/acme-o1/p/web-p1/iam";
export const SA_ROUTE = `${IAM_ROUTE}/service-accounts/ci-bot-${SA_ID}`;

export const serviceAccount = (overrides: Record<string, unknown> = {}) => ({
  serviceAccountId: SA_ID,
  projectId: PROJECT_ID,
  name: "ci-bot",
  ...overrides,
});

export const GROUP_ID = "44444444-4444-4444-8444-444444444444";
export const GROUP_ROUTE = `${IAM_ROUTE}/groups/platform-team-${GROUP_ID}`;

export const group = (overrides: Record<string, unknown> = {}) => ({
  groupId: GROUP_ID,
  projectId: PROJECT_ID,
  name: "platform-team",
  ...overrides,
});

export const roleBinding = (overrides: Record<string, unknown> = {}) => ({
  roleBindingId: "rb-1",
  projectId: PROJECT_ID,
  principal: { principalType: 1, principalId: "user-1" },
  roleId: "role-1",
  ...overrides,
});

export const accessRequest = (overrides: Record<string, unknown> = {}) => ({
  accessRequestId: "req-1",
  projectId: PROJECT_ID,
  requester: { principalId: "user-1", principalType: 1 },
  requestedRoleId: "role-1",
  status: 1,
  reason: "Need access",
  createTime: { seconds: 1000n },
  decideTime: undefined,
  decidedBy: "",
  ...overrides,
});

export function createMockApiClients(overrides: Record<string, Record<string, unknown>> = {}): ApiClients {
  return {
    iamAdmin: {
      listAccessRequests: vi.fn().mockResolvedValue({ accessRequests: [] }),
      approveAccessRequest: vi.fn().mockResolvedValue({}),
      rejectAccessRequest: vi.fn().mockResolvedValue({}),
      listServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [] }),
      getServiceAccount: vi.fn().mockResolvedValue(serviceAccount()),
      createServiceAccount: vi
        .fn()
        .mockResolvedValue({ serviceAccount: serviceAccount(), clientId: "cid", clientSecret: "s3cret" }),
      deleteServiceAccount: vi.fn().mockResolvedValue({}),
      rotateServiceAccountKey: vi.fn().mockResolvedValue({ clientId: "cid", clientSecret: "new-s3cret" }),
      listGroups: vi.fn().mockResolvedValue({ groups: [] }),
      getGroup: vi.fn().mockResolvedValue(group()),
      createGroup: vi.fn().mockResolvedValue(group()),
      deleteGroup: vi.fn().mockResolvedValue({}),
      listGroupMembers: vi.fn().mockResolvedValue({ members: [] }),
      addGroupMember: vi.fn().mockResolvedValue({}),
      removeGroupMember: vi.fn().mockResolvedValue({}),
      listRoleBindings: vi.fn().mockResolvedValue({ roleBindings: [] }),
      createRoleBinding: vi.fn().mockResolvedValue({}),
      deleteRoleBinding: vi.fn().mockResolvedValue({}),
      listRoles: vi.fn().mockResolvedValue({
        roles: [
          { roleId: "role-1", name: "Deployer" },
          { roleId: "role-2", name: "Viewer" },
        ],
      }),
      listUsers: vi.fn().mockResolvedValue({ users: [{ userId: "user-1", email: "user-1@example.com" }] }),
      listWorkloadIdentityBindings: vi.fn().mockResolvedValue({ bindings: [] }),
      createWorkloadIdentityBinding: vi.fn().mockResolvedValue({}),
      deleteWorkloadIdentityBinding: vi.fn().mockResolvedValue({}),
      ...overrides.iamAdmin,
    },
    projectAdmin: {
      listEnvironments: vi.fn().mockResolvedValue({
        environments: [
          { environmentId: "env-1", name: "production" },
          { environmentId: "env-2", name: "staging" },
        ],
      }),
      ...overrides.projectAdmin,
    },
    applicationAdmin: {
      listApplications: vi.fn().mockResolvedValue({ applications: [{ applicationId: "app-1", displayName: "web" }] }),
      ...overrides.applicationAdmin,
    },
    functionAdmin: {
      listFunctions: vi.fn().mockResolvedValue({
        functions: [{ functionId: "fn-1", name: "resize", settings: { displayName: "Resizer" } }],
      }),
      ...overrides.functionAdmin,
    },
    jobAdmin: {
      listJobs: vi.fn().mockResolvedValue({
        jobs: [{ jobId: "job-1", name: "nightly", settings: { displayName: "Nightly batch" } }],
      }),
      ...overrides.jobAdmin,
    },
  } as unknown as ApiClients;
}

export function renderIam(apiClients: ApiClients, route = `${IAM_ROUTE}/service-accounts`) {
  return renderFeature(
    <CurrentOrganizationProvider organizationId="org-1">
      <CurrentProjectProvider projectId={PROJECT_ID}>
        <Routes>
          <Route path="/o/:org/p/:project/iam/*" element={<IamRoutes apiClients={apiClients} />} />
        </Routes>
      </CurrentProjectProvider>
    </CurrentOrganizationProvider>,
    { route },
  );
}
