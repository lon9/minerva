import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { ScopedRouter } from "../../test/scoped-router";
import { ServiceGate } from "./service-gate";

function createMockApiClients(listEnabledServices: ReturnType<typeof vi.fn>): ApiClients {
  return { projectAdmin: { listEnabledServices } as any } as unknown as ApiClients;
}

function enabledResponse(...serviceNames: string[]) {
  return vi.fn().mockResolvedValue({
    enabledServices: serviceNames.map((serviceName) => ({ projectId: "project-1", serviceName })),
  });
}

function renderGate(apiClients: ApiClients, storedProjectId = "project-1") {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <CurrentProjectProvider projectId={storedProjectId}>
        <ScopedRouter scope="project">
          <ServiceGate service="database" titleKey="databases.title" apiClients={apiClients}>
            <p>database page</p>
          </ServiceGate>
        </ScopedRouter>
      </CurrentProjectProvider>
    </QueryClientProvider>,
  );
}

describe("ServiceGate", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("renders the page when the service is enabled for the project", async () => {
    const listEnabledServices = enabledResponse("database");

    renderGate(createMockApiClients(listEnabledServices));

    expect(await screen.findByText("database page")).toBeTruthy();
    expect(listEnabledServices).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("explains the service is not enabled and links to the Services page when it is off", async () => {
    const clients = createMockApiClients(enabledResponse("application"));

    renderGate(clients);

    expect(await screen.findByText(/databases is not enabled for this project/i)).toBeTruthy();
    expect(screen.getByRole("link", { name: /services/i }).getAttribute("href")).toBe("/o/acme-o1/p/web-p1/services");
    expect(screen.queryByText("database page")).toBeNull();
  });

  it("does not render the page while the enabled services are still loading", () => {
    const pending = vi.fn().mockReturnValue(new Promise(() => {}));

    renderGate(createMockApiClients(pending));

    expect(screen.queryByText("database page")).toBeNull();
    expect(screen.queryByText(/is not enabled/i)).toBeNull();
  });

  it("renders the page without asking when no project is selected, so it can ask for one", () => {
    const listEnabledServices = enabledResponse();

    renderGate(createMockApiClients(listEnabledServices), "");

    expect(screen.getByText("database page")).toBeTruthy();
    expect(listEnabledServices).not.toHaveBeenCalled();
  });

  it("renders the page when the lookup fails, leaving the decision to the server", async () => {
    const failing = vi.fn().mockRejectedValue(new ConnectError("boom", Code.Unavailable));

    renderGate(createMockApiClients(failing));

    expect(await screen.findByText("database page")).toBeTruthy();
  });

  it("sets the tab title when the service is not enabled, so the screen can be told apart", async () => {
    document.title = "stale title";

    renderGate(createMockApiClients(enabledResponse("build")));

    await screen.findByRole("heading", { level: 1 });
    expect(document.title).toMatch(/^Databases · /);
  });
});
