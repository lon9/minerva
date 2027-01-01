import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  AccessRequestSchema,
  AccessRequestStatus,
  ClusterInfoSchema,
  FiringAlertSchema,
  IdentityProviderSchema,
  ListAccessRequestsResponseSchema,
  ListClustersResponseSchema,
  ListFiringAlertsResponseSchema,
  ListIdentityProvidersResponseSchema,
  ListOrphanedResourcesResponseSchema,
  ListProjectDeletionsResponseSchema,
  ListTrustedSystemServicesResponseSchema,
  OrphanKindCountSchema,
  ProjectDeletionSummarySchema,
  ProjectDeletionTaskCountsSchema,
  ProjectState,
  TrustedSystemServiceSchema,
} from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { initializeI18n } from "@minerva/i18n";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { getRuntimeConfig } from "../../lib/runtime-config";
import OperatorDashboardFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));
vi.mock("../../lib/runtime-config", () => ({ getRuntimeConfig: vi.fn() }));

initializeI18n();

const healthy = {
  listAccessRequests: vi.fn(),
  listProjectDeletions: vi.fn(),
  listOrphanedResources: vi.fn(),
  listTrustedSystemServices: vi.fn(),
  listIdentityProviders: vi.fn(),
  listClusters: vi.fn(),
  listFiringAlerts: vi.fn(),
};

function stubRpcs(overrides: Partial<Record<keyof typeof healthy, unknown>> = {}) {
  healthy.listAccessRequests.mockResolvedValue(
    create(ListAccessRequestsResponseSchema, {
      accessRequests: [
        create(AccessRequestSchema, { status: AccessRequestStatus.PENDING }),
        create(AccessRequestSchema, { status: AccessRequestStatus.PENDING }),
        create(AccessRequestSchema, { status: AccessRequestStatus.APPROVED }),
      ],
    }),
  );
  healthy.listProjectDeletions.mockResolvedValue(
    create(ListProjectDeletionsResponseSchema, {
      deletions: [
        create(ProjectDeletionSummarySchema, { state: ProjectState.DELETE_REQUESTED }),
        create(ProjectDeletionSummarySchema, {
          state: ProjectState.DELETING,
          taskCounts: create(ProjectDeletionTaskCountsSchema, { failed: 1 }),
        }),
      ],
    }),
  );
  healthy.listOrphanedResources.mockResolvedValue(
    create(ListOrphanedResourcesResponseSchema, {
      counts: [create(OrphanKindCountSchema, { kind: "Application", count: 3 })],
    }),
  );
  healthy.listTrustedSystemServices.mockResolvedValue(
    create(ListTrustedSystemServicesResponseSchema, {
      trustedSystemServices: [create(TrustedSystemServiceSchema, {})],
    }),
  );
  healthy.listIdentityProviders.mockResolvedValue(
    create(ListIdentityProvidersResponseSchema, {
      providers: [
        create(IdentityProviderSchema, { enabled: true }),
        create(IdentityProviderSchema, { enabled: false }),
      ],
    }),
  );
  healthy.listClusters.mockResolvedValue(
    create(ListClustersResponseSchema, {
      clusters: [
        create(ClusterInfoSchema, { clusterId: "a", state: "ACTIVE", capacityUnits: 100, reservedUnits: 95 }),
        create(ClusterInfoSchema, { clusterId: "b", state: "DRAINING", capacityUnits: 100, reservedUnits: 5 }),
      ],
    }),
  );
  healthy.listFiringAlerts.mockResolvedValue(
    create(ListFiringAlertsResponseSchema, {
      alerts: [
        create(FiringAlertSchema, { name: "ProjectDeletionStuck", severity: "warning", summary: "stuck" }),
        create(FiringAlertSchema, { name: "EventbusConsumerStalled", severity: "critical" }),
      ],
    }),
  );
  vi.mocked(getRuntimeConfig).mockReturnValue({
    grafanaUrl: "https://grafana.example/",
    runbookUrl: "javascript:alert(1)",
  } as never);
  for (const [name, value] of Object.entries(overrides)) {
    healthy[name as keyof typeof healthy].mockImplementation(value as never);
  }
  vi.mocked(useAuth).mockReturnValue({} as never);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    iamPlatformAdmin: healthy,
    projectPlatformAdmin: healthy,
    applicationPlatformAdmin: healthy,
  } as never);
}

function renderDashboard() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <MemoryRouter>
      <QueryClientProvider client={queryClient}>
        <OperatorDashboardFeature />
      </QueryClientProvider>
    </MemoryRouter>,
  );
}

beforeEach(() => vi.clearAllMocks());

describe("OperatorDashboardFeature", () => {
  it("summarises what needs attention in each area", async () => {
    stubRpcs();
    renderDashboard();

    const requests = await screen.findByRole("region", { name: "Access requests" });
    expect(await within(requests).findByText("2")).toBeTruthy();
    const deletions = screen.getByRole("region", { name: "Project deletions" });
    expect(await within(deletions).findByText("In grace period: 1")).toBeTruthy();
    expect(within(deletions).getByText("Stuck on a failed task: 1")).toBeTruthy();
    const orphans = screen.getByRole("region", { name: "Orphaned resources" });
    expect(await within(orphans).findByText("3")).toBeTruthy();
    expect(await screen.findByText("1 trusted system service")).toBeTruthy();
    expect(screen.getByText("Enabled: 1")).toBeTruthy();
  });

  it("flags clusters that could not be checked on the Orphaned resources card", async () => {
    stubRpcs();
    healthy.listOrphanedResources.mockResolvedValue(
      create(ListOrphanedResourcesResponseSchema, {
        counts: [create(OrphanKindCountSchema, { kind: "Application", count: 0 })],
        unreachableClusterIds: ["wl2"],
      }),
    );
    renderDashboard();

    const orphans = await screen.findByRole("region", { name: "Orphaned resources" });
    expect(await within(orphans).findByText("Not checked: wl2")).toBeTruthy();
  });

  it("shows how many alerts are firing and their names in the Monitoring card", async () => {
    stubRpcs();
    renderDashboard();

    const monitoring = await screen.findByRole("region", { name: "Monitoring" });
    expect(await within(monitoring).findByText("Firing alerts: 2")).toBeTruthy();
    expect(within(monitoring).getByText("ProjectDeletionStuck")).toBeTruthy();
    expect(within(monitoring).getByText("EventbusConsumerStalled")).toBeTruthy();
  });

  it("groups alerts that share a name and shows how many there are", async () => {
    stubRpcs({
      listFiringAlerts: () =>
        Promise.resolve(
          create(ListFiringAlertsResponseSchema, {
            alerts: [
              create(FiringAlertSchema, { name: "MeteringCollectionLagging" }),
              create(FiringAlertSchema, { name: "MeteringCollectionLagging" }),
              create(FiringAlertSchema, { name: "MeteringCollectionLagging" }),
            ],
          }),
        ),
    });
    renderDashboard();

    const monitoring = await screen.findByRole("region", { name: "Monitoring" });
    expect(await within(monitoring).findByText("Firing alerts: 3")).toBeTruthy();
    expect(within(monitoring).getByText("MeteringCollectionLagging ×3")).toBeTruthy();
  });

  it("says no alerts are firing when the list is empty", async () => {
    stubRpcs({ listFiringAlerts: () => Promise.resolve(create(ListFiringAlertsResponseSchema, {})) });
    renderDashboard();

    const monitoring = await screen.findByRole("region", { name: "Monitoring" });
    expect(await within(monitoring).findByText("No alerts firing")).toBeTruthy();
  });

  it("says the alert count is not available when Alertmanager is not configured", async () => {
    stubRpcs({ listFiringAlerts: () => Promise.reject(new ConnectError("off", Code.Unimplemented)) });
    renderDashboard();

    const monitoring = await screen.findByRole("region", { name: "Monitoring" });
    expect(
      await within(monitoring).findByText(
        "Alert count is not available: Alertmanager is not configured for Project Service.",
      ),
    ).toBeTruthy();
  });

  it("says the alerts could not be read when Alertmanager is unreachable", async () => {
    stubRpcs({ listFiringAlerts: () => Promise.reject(new ConnectError("down", Code.Unavailable)) });
    renderDashboard();

    const monitoring = await screen.findByRole("region", { name: "Monitoring" });
    expect(await within(monitoring).findByText("Could not read the firing alerts.")).toBeTruthy();
  });

  it("summarises the clusters and links only the configured http(s) monitoring entry points", async () => {
    stubRpcs();
    renderDashboard();

    const clusters = await screen.findByRole("region", { name: "Clusters" });
    expect(await within(clusters).findByText("2 clusters")).toBeTruthy();
    expect(within(clusters).getByText("Nearly full: 1")).toBeTruthy();
    expect(within(clusters).getByText("Draining: 1")).toBeTruthy();
    const monitoring = screen.getByRole("region", { name: "Monitoring" });
    expect(within(monitoring).getByRole("link", { name: "Grafana" }).getAttribute("href")).toBe(
      "https://grafana.example/",
    );
    expect(within(monitoring).queryByRole("link", { name: "Runbook" })).toBeNull();
    expect(within(monitoring).queryByRole("link", { name: "Alertmanager" })).toBeNull();
  });

  it("fails one card without hiding the others", async () => {
    stubRpcs({
      listOrphanedResources: () => Promise.reject(new ConnectError("down", Code.Unavailable)),
    });
    renderDashboard();

    const orphans = await screen.findByRole("region", { name: "Orphaned resources" });
    expect(await within(orphans).findByRole("button", { name: "Retry" })).toBeTruthy();
    const requests = screen.getByRole("region", { name: "Access requests" });
    expect(await within(requests).findByText("2")).toBeTruthy();
  });

  it("links each card to its page", async () => {
    stubRpcs();
    renderDashboard();

    const requests = await screen.findByRole("region", { name: "Access requests" });
    expect(within(requests).getByRole("link", { name: "View all" }).getAttribute("href")).toBe("/access-requests");
  });
});
