import type { ApiClients } from "@minerva/api-client";
import { initializeI18n } from "@minerva/i18n";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { ApiClientsProvider } from "../../lib/api-clients-context";
import { ScopeBreadcrumb } from "./scope-breadcrumb";

initializeI18n();

const O1 = "11111111-1111-4111-8111-111111111111";
const O2 = "11111111-1111-4111-8111-222222222222";
const P1 = "22222222-2222-4222-8222-111111111111";
const P2 = "22222222-2222-4222-8222-222222222222";
const E1 = "33333333-3333-4333-8333-111111111111";
const E2 = "33333333-3333-4333-8333-222222222222";

function makeClients(): ApiClients {
  return {
    organizationAdmin: {
      listOrganizations: vi.fn().mockResolvedValue({
        organizations: [
          { organizationId: O1, name: "acme" },
          { organizationId: O2, name: "globex" },
        ],
      }),
    },
    projectAdmin: {
      listProjects: vi.fn().mockResolvedValue({
        projects: [
          { projectId: P1, name: "web" },
          { projectId: P2, name: "api" },
        ],
      }),
      listEnvironments: vi.fn().mockResolvedValue({
        environments: [
          { environmentId: E1, name: "prod" },
          { environmentId: E2, name: "dev" },
        ],
      }),
    },
  } as unknown as ApiClients;
}

function Location() {
  return <span data-testid="location">{useLocation().pathname}</span>;
}

function renderAt(path: string, clients = makeClients()) {
  const router = createMemoryRouter(
    [
      {
        // The shell is the layout parent of every scoped route, like in router.tsx.
        path: "/",
        element: (
          <>
            <ScopeBreadcrumb />
            <Location />
          </>
        ),
        children: [
          { path: "o", element: null },
          { path: "o/:org/*", element: null },
          { path: "o/:org/p/:project/*", element: null },
          { path: "o/:org/p/:project/e/:env/*", element: null },
        ],
      },
    ],
    { initialEntries: [path] },
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ApiClientsProvider apiClients={clients}>
        <RouterProvider router={router} />
      </ApiClientsProvider>
    </QueryClientProvider>,
  );
  return { clients };
}

const ENV_PATH = `/o/acme-${O1}/p/web-${P1}/e/prod-${E1}/functions`;

describe("ScopeBreadcrumb", () => {
  it("shows the current organization, project and environment from the URL", () => {
    renderAt(ENV_PATH);

    const nav = screen.getByRole("navigation", { name: "Current scope" });
    expect(nav.textContent).toContain("acme");
    expect(nav.textContent).toContain("web");
    expect(nav.textContent).toContain("prod");
  });

  it("shows only the segments the URL has entered", () => {
    renderAt(`/o/acme-${O1}/members`);

    expect(screen.queryByRole("button", { name: /Switch project/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /Switch environment/ })).toBeNull();
    expect(screen.getByRole("button", { name: /Switch organization/ })).toBeTruthy();
  });

  it("shows 'All environments' on project-level pages so the scope stays visible", () => {
    renderAt(`/o/acme-${O1}/p/web-${P1}/storage`);

    const link = screen.getByRole("link", { name: "All environments" });
    expect(link.getAttribute("href")).toBe(`/o/acme-${O1}/p/web-${P1}/environments`);
    expect(screen.queryByRole("button", { name: /Switch environment/ })).toBeNull();
  });

  it("shows the environment switcher instead of 'All environments' inside an environment", () => {
    renderAt(ENV_PATH);

    expect(screen.queryByRole("link", { name: "All environments" })).toBeNull();
  });

  it("shows nothing outside an organization", () => {
    renderAt("/o");

    expect(screen.queryByRole("navigation", { name: "Current scope" })).toBeNull();
  });

  it("switches organization to that organization's overview", async () => {
    const user = userEvent.setup();
    renderAt(ENV_PATH);

    await user.click(screen.getByRole("button", { name: /Switch organization/ }));
    await user.click(await screen.findByRole("menuitem", { name: "globex" }));

    expect(screen.getByTestId("location").textContent).toBe(`/o/globex-${O2}`);
  });

  it("switches project to that project's dashboard", async () => {
    const user = userEvent.setup();
    renderAt(ENV_PATH);

    await user.click(screen.getByRole("button", { name: /Switch project/ }));
    await user.click(await screen.findByRole("menuitem", { name: "api" }));

    expect(screen.getByTestId("location").textContent).toBe(`/o/acme-${O1}/p/api-${P2}`);
  });

  it("switches environment while staying on the same kind of page", async () => {
    const user = userEvent.setup();
    renderAt(ENV_PATH);

    await user.click(screen.getByRole("button", { name: /Switch environment/ }));
    await user.click(await screen.findByRole("menuitem", { name: "dev" }));

    expect(screen.getByTestId("location").textContent).toBe(`/o/acme-${O1}/p/web-${P1}/e/dev-${E2}/functions`);
  });

  it("offers the full list from each menu", async () => {
    const user = userEvent.setup();
    renderAt(ENV_PATH);

    await user.click(screen.getByRole("button", { name: /Switch project/ }));
    await user.click(await screen.findByRole("menuitem", { name: "All projects" }));

    expect(screen.getByTestId("location").textContent).toBe(`/o/acme-${O1}`);
  });

  it("marks the current item in an open menu", async () => {
    const user = userEvent.setup();
    renderAt(ENV_PATH);

    await user.click(screen.getByRole("button", { name: /Switch project/ }));

    expect((await screen.findByRole("menuitem", { name: "web" })).getAttribute("aria-current")).toBe("true");
    expect(screen.getByRole("menuitem", { name: "api" }).getAttribute("aria-current")).toBeNull();
  });

  it("does not fetch the lists until a menu is opened", () => {
    const { clients } = renderAt(ENV_PATH);

    expect(clients.organizationAdmin.listOrganizations).not.toHaveBeenCalled();
    expect(clients.projectAdmin.listProjects).not.toHaveBeenCalled();
    expect(clients.projectAdmin.listEnvironments).not.toHaveBeenCalled();
  });
});
