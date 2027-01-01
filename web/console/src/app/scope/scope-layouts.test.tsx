import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { initializeI18n } from "@minerva/i18n";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, type RouteObject, RouterProvider, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClientsProvider } from "../../lib/api-clients-context";
import { useCurrentOrganization } from "../../lib/current-organization-context";
import { useCurrentProject } from "../../lib/current-project-context";
import { readLastEnvironment, readLastScope, rememberLastScope } from "../../lib/routing/last-scope";
import { EnvironmentScope, OrganizationScope, ProjectScope } from "./scope-layouts";

initializeI18n();

const ORG_ID = "11111111-1111-4111-8111-111111111111";
const PROJECT_ID = "22222222-2222-4222-8222-222222222222";
const ENV_ID = "33333333-3333-4333-8333-333333333333";
const ORG = `acme-${ORG_ID}`;
const PROJECT = `web-${PROJECT_ID}`;
const ENV = `prod-${ENV_ID}`;

function Probe() {
  const { organizationId } = useCurrentOrganization();
  const { projectId, environmentId } = useCurrentProject();
  const { pathname, search, hash } = useLocation();
  return (
    <div>
      <span data-testid="ids">{[organizationId, projectId, environmentId].join("|")}</span>
      <span data-testid="url">{pathname + search + hash}</span>
    </div>
  );
}

const routes: RouteObject[] = [
  {
    path: "o/:org",
    element: <OrganizationScope />,
    children: [
      { path: "members", element: <Probe /> },
      {
        path: "p/:project",
        element: <ProjectScope />,
        children: [
          { index: true, element: <Probe /> },
          {
            path: "e/:env",
            element: <EnvironmentScope />,
            children: [{ path: "applications", element: <Probe /> }],
          },
        ],
      },
    ],
  },
];

function makeClients(overrides: { organization?: unknown; project?: unknown; environment?: unknown } = {}) {
  const resolve = (value: unknown, fallback: unknown) => {
    const v = value ?? fallback;
    return v instanceof Error ? vi.fn().mockRejectedValue(v) : vi.fn().mockResolvedValue(v);
  };
  return {
    organizationAdmin: {
      getOrganization: resolve(overrides.organization, { organizationId: ORG_ID, name: "acme" }),
    },
    projectAdmin: {
      getProject: resolve(overrides.project, { projectId: PROJECT_ID, name: "web", organizationId: ORG_ID }),
      getEnvironment: resolve(overrides.environment, { environmentId: ENV_ID, name: "prod", projectId: PROJECT_ID }),
    },
  } as unknown as ApiClients;
}

function renderAt(path: string, apiClients: ApiClients) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={queryClient}>
      <ApiClientsProvider apiClients={apiClients}>
        <RouterProvider router={router} />
      </ApiClientsProvider>
    </QueryClientProvider>,
  );
  return router;
}

describe("scope layouts", () => {
  beforeEach(() => window.localStorage.clear());

  it("provides the ids from a canonical URL to descendants", async () => {
    const clients = makeClients();

    renderAt(`/o/${ORG}/p/${PROJECT}/e/${ENV}/applications`, clients);

    await waitFor(() => expect(screen.getByTestId("ids").textContent).toBe(`${ORG_ID}|${PROJECT_ID}|${ENV_ID}`));
    expect(clients.projectAdmin.getEnvironment).toHaveBeenCalledWith({ projectId: PROJECT_ID, environmentId: ENV_ID });
  });

  it("leaves the environment empty on routes without /e/:env", async () => {
    renderAt(`/o/${ORG}/p/${PROJECT}`, makeClients());

    await waitFor(() => expect(screen.getByTestId("ids").textContent).toBe(`${ORG_ID}|${PROJECT_ID}|`));
  });

  it("leaves project and environment empty on organization-level routes", async () => {
    renderAt(`/o/${ORG}/members`, makeClients());

    await waitFor(() => expect(screen.getByTestId("ids").textContent).toBe(`${ORG_ID}||`));
  });

  it("replaces a stale name with the canonical one, keeping the rest of the URL", async () => {
    const router = renderAt(`/o/old-name-${ORG_ID}/p/${PROJECT}/e/${ENV}/applications?q=a#top`, makeClients());

    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/p/${PROJECT}/e/${ENV}/applications`));
    expect(router.state.location.search).toBe("?q=a");
    expect(router.state.location.hash).toBe("#top");
    expect(router.state.historyAction).toBe("REPLACE");
  });

  it("canonicalises a bare id", async () => {
    const router = renderAt(`/o/${ORG_ID}/members`, makeClients());

    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/members`));
  });

  it("shows not-found without calling the API when the segment has no id", async () => {
    const clients = makeClients();

    renderAt(`/o/acme/members`, clients);

    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
    expect(clients.organizationAdmin.getOrganization).not.toHaveBeenCalled();
  });

  it("shows not-found when the resource does not exist", async () => {
    renderAt(
      `/o/${ORG}/members`,
      makeClients({ organization: new ConnectError("no such organization", Code.NotFound) }),
    );

    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
  });

  it("shows forbidden when the caller may not see the resource", async () => {
    renderAt(`/o/${ORG}/members`, makeClients({ organization: new ConnectError("denied", Code.PermissionDenied) }));

    expect(await screen.findByRole("heading", { name: /access denied/i })).toBeTruthy();
  });

  it("shows not-found when the project belongs to another organization", async () => {
    renderAt(
      `/o/${ORG}/p/${PROJECT}`,
      makeClients({ project: { projectId: PROJECT_ID, name: "web", organizationId: "someone-else" } }),
    );

    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
  });

  it("shows not-found when the environment belongs to another project", async () => {
    renderAt(
      `/o/${ORG}/p/${PROJECT}/e/${ENV}/applications`,
      makeClients({ environment: { environmentId: ENV_ID, name: "prod", projectId: "another-project" } }),
    );

    expect(await screen.findByRole("heading", { name: /not found/i })).toBeTruthy();
  });

  it("surfaces other failures with a retry instead of a misleading not-found", async () => {
    renderAt(`/o/${ORG}/members`, makeClients({ organization: new ConnectError("boom", Code.Unavailable) }));

    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByRole("button", { name: /retry/i })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: /not found/i })).toBeNull();
  });

  it("remembers the organization and project it resolved for the next visit to /", async () => {
    renderAt(`/o/${ORG}/p/${PROJECT}`, makeClients());

    await waitFor(() => expect(readLastScope()).toEqual({ org: ORG, project: PROJECT }));
  });

  it("remembers only the organization on organization-level routes", async () => {
    renderAt(`/o/${ORG}/members`, makeClients());

    await waitFor(() => expect(readLastScope()).toEqual({ org: ORG }));
  });

  it("remembers the environment per project", async () => {
    renderAt(`/o/${ORG}/p/${PROJECT}/e/${ENV}/applications`, makeClients());

    await waitFor(() => expect(readLastEnvironment(PROJECT_ID)).toBe(ENV));
  });

  it("forgets the remembered scope when it turns out to be gone", async () => {
    rememberLastScope({ org: ORG });

    renderAt(`/o/${ORG}/members`, makeClients({ organization: new ConnectError("gone", Code.NotFound) }));

    await screen.findByRole("heading", { name: /not found/i });
    expect(readLastScope()).toBeNull();
  });
});
