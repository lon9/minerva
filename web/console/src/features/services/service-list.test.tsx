import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { ResourcePhase } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { ENABLE_POLL_MS } from "./enable-service";
import { ServiceList } from "./service-list";

const AVAILABLE_SERVICES = [
  {
    serviceName: "application",
    description: "Run applications in Environments",
    requiredServices: [],
    optionalServices: [],
  },
  {
    serviceName: "build",
    description: "Build container images from source",
    requiredServices: ["application", "registry"],
    optionalServices: [],
  },
  {
    serviceName: "release",
    description: "Roll out images to Environments",
    requiredServices: ["application", "build"],
    optionalServices: [],
  },
  {
    serviceName: "function",
    description: "Run functions on HTTP and event triggers",
    requiredServices: ["pubsub"],
    optionalServices: ["build"],
  },
];

function createMockApiClients(enabled: string[] = [], available = AVAILABLE_SERVICES): ApiClients {
  return {
    iamAdmin: {} as any,
    iamAuthz: {} as any,
    audit: {} as any,
    notification: {} as any,
    organizationAdmin: {} as any,
    projectAdmin: {
      listEnabledServices: vi.fn().mockResolvedValue({
        enabledServices: enabled.map((serviceName) => ({ projectId: "project-1", serviceName })),
      }),
      listAvailableServices: vi.fn().mockResolvedValue({ services: available }),
      enableService: vi.fn().mockResolvedValue({}),
      disableService: vi.fn().mockResolvedValue({}),
    } as any,
  };
}

function renderWithProviders(component: React.ReactElement, storedProjectId = "project-1") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <CurrentProjectProvider projectId={storedProjectId}>{component}</CurrentProjectProvider>
    </QueryClientProvider>,
  );
}

describe("ServiceList", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("asks to select a project when none is selected", () => {
    const clients = createMockApiClients();

    renderWithProviders(<ServiceList apiClients={clients} />, "");

    expect(screen.getByText(/select a project/i)).toBeTruthy();
    expect(clients.projectAdmin.listEnabledServices).not.toHaveBeenCalled();
  });

  it("shows Enable for services that are off and Disable for those that are on", async () => {
    const clients = createMockApiClients(["application"]);

    renderWithProviders(<ServiceList apiClients={clients} />);

    expect(await screen.findByRole("button", { name: /disable application/i })).toBeTruthy();
    expect(screen.getByRole("button", { name: /enable build/i })).toBeTruthy();
    expect(clients.projectAdmin.listEnabledServices).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("enables a service for the current project", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();

    renderWithProviders(<ServiceList apiClients={clients} />);
    await user.click(await screen.findByRole("button", { name: /enable application/i }));

    await waitFor(() =>
      expect(clients.projectAdmin.enableService).toHaveBeenCalledWith({
        projectId: "project-1",
        serviceName: "application",
      }),
    );
  });

  it("says it is waiting until the server reports the enablement active", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const clients = createMockApiClients();
      let phase = ResourcePhase.IN_PROGRESS;
      clients.projectAdmin.listEnabledServices = vi.fn(async () => ({
        enabledServices: vi.mocked(clients.projectAdmin.enableService).mock.calls.length
          ? [{ projectId: "project-1", serviceName: "application", status: { phase } }]
          : [],
      })) as any;
      renderWithProviders(<ServiceList apiClients={clients} />);

      await user.click(await screen.findByRole("button", { name: /enable application/i }));

      expect(await screen.findByRole("status")).toHaveProperty("textContent", expect.stringMatching(/waiting/i));
      expect((screen.getByRole("button", { name: /enable build/i }) as HTMLButtonElement).disabled).toBe(true);
      await vi.advanceTimersByTimeAsync(ENABLE_POLL_MS);
      expect(screen.queryByRole("status")).not.toBeNull();
      phase = ResourcePhase.AVAILABLE;
      await vi.advanceTimersByTimeAsync(ENABLE_POLL_MS);
      await waitFor(() => expect(screen.queryByRole("status")).toBeNull());
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows a service still being applied as Enabling", async () => {
    const clients = createMockApiClients();
    clients.projectAdmin.listEnabledServices = vi.fn().mockResolvedValue({
      enabledServices: [
        { projectId: "project-1", serviceName: "release", status: { phase: ResourcePhase.IN_PROGRESS } },
      ],
    }) as any;

    renderWithProviders(<ServiceList apiClients={clients} />);

    expect(await screen.findByText("Enabling")).toBeTruthy();
  });

  it("disables a service for the current project", async () => {
    const clients = createMockApiClients(["release"]);
    const user = userEvent.setup();

    renderWithProviders(<ServiceList apiClients={clients} />);
    await user.click(await screen.findByRole("button", { name: /disable release/i }));

    await waitFor(() =>
      expect(clients.projectAdmin.disableService).toHaveBeenCalledWith({
        projectId: "project-1",
        serviceName: "release",
      }),
    );
  });

  it("shows a permission message when enabling is denied", async () => {
    const clients = createMockApiClients();
    clients.projectAdmin.enableService = vi
      .fn()
      .mockRejectedValue(new ConnectError("principal lacks permission project.services.enable", Code.PermissionDenied));
    const user = userEvent.setup();

    renderWithProviders(<ServiceList apiClients={clients} />);
    await user.click(await screen.findByRole("button", { name: /enable application/i }));

    expect(await screen.findByText(/don't have permission/i)).toBeTruthy();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
  });

  it("lists the services the server reports as available, with their declared descriptions", async () => {
    const clients = createMockApiClients();

    renderWithProviders(<ServiceList apiClients={clients} />);

    expect(await screen.findByText("Run functions on HTTP and event triggers")).toBeTruthy();
    expect(screen.getByRole("button", { name: /enable function/i })).toBeTruthy();
    expect(clients.projectAdmin.listAvailableServices).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("shows a service the console has never heard of once the server reports it", async () => {
    const clients = createMockApiClients(
      [],
      [
        {
          serviceName: "brand-new",
          description: "Declared by the service itself",
          requiredServices: [],
          optionalServices: [],
        },
      ],
    );

    renderWithProviders(<ServiceList apiClients={clients} />);

    expect(await screen.findByText("Declared by the service itself")).toBeTruthy();
    expect(screen.getByRole("button", { name: /enable brand-new/i })).toBeTruthy();
  });

  it("shows what a service needs and what it can optionally use", async () => {
    const clients = createMockApiClients();

    renderWithProviders(<ServiceList apiClients={clients} />);

    expect(await screen.findByText(/needs pubsub/i)).toBeTruthy();
    expect(screen.getByText(/optional: build/i)).toBeTruthy();
  });

  it("shows an error when the available services cannot be loaded", async () => {
    const clients = createMockApiClients();
    clients.projectAdmin.listAvailableServices = vi.fn().mockRejectedValue(new ConnectError("boom", Code.Unavailable));

    renderWithProviders(<ServiceList apiClients={clients} />);

    expect(await screen.findByText(/boom/)).toBeTruthy();
  });

  it("sets the tab title so the screen can be told apart from the previous one", async () => {
    document.title = "stale title";

    renderWithProviders(<ServiceList apiClients={createMockApiClients()} />);

    await screen.findByText("application");
    expect(document.title).toMatch(/^Services · /);
  });
});
