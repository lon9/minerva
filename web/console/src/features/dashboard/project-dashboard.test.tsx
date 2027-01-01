import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { buildStatus, withDerivedStatus } from "../../test/status-fixtures";
import { ProjectDashboard } from "./project-dashboard";

const ROUTE = "/o/acme-org1/p/web-proj1";
const READY = [{ type: "Ready", status: "True", reason: "", message: "" }];
const NOT_READY = [{ type: "Ready", status: "False", reason: "", message: "" }];

const ENVIRONMENTS = [
  { environmentId: "env-1", projectId: "proj1", name: "production" },
  { environmentId: "env-2", projectId: "proj1", name: "staging" },
];

function createMockApiClients(overrides: Record<string, Record<string, unknown>> = {}): ApiClients {
  const clients = {
    projectAdmin: { listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }) },
    applicationAdmin: { listApplications: vi.fn().mockResolvedValue({ applications: [] }) },
    functionAdmin: { listFunctions: vi.fn().mockResolvedValue({ functions: [] }) },
    databaseAdmin: { listDatabases: vi.fn().mockResolvedValue({ databases: [] }) },
    buildAdmin: { listBuilds: vi.fn().mockResolvedValue({ builds: [] }) },
    metering: { getProjectUsage: vi.fn().mockResolvedValue({ series: [], incompletePeriods: 0 }) },
    audit: { listAuditEvents: vi.fn().mockResolvedValue({ events: [], nextPageToken: "" }) },
    notification: { getUnreadCount: vi.fn().mockResolvedValue({ unreadCount: 0n }) },
    pubsub: { getLimits: vi.fn().mockResolvedValue({ limits: [] }) },
    routing: { getLimits: vi.fn().mockResolvedValue({ limits: [] }) },
    storageAdmin: { getLimits: vi.fn().mockResolvedValue({ limits: [] }) },
  };
  for (const [service, methods] of Object.entries(overrides)) {
    Object.assign((clients as Record<string, object>)[service], methods);
  }
  return clients as unknown as ApiClients;
}

function renderDashboard(clients: ApiClients) {
  return renderFeature(
    <Routes>
      <Route
        path="/o/:org/p/:project"
        element={
          <CurrentProjectProvider projectId="proj1">
            <ProjectDashboard apiClients={clients} />
          </CurrentProjectProvider>
        }
      />
    </Routes>,
    { route: ROUTE },
  );
}

const application = (overrides: Record<string, unknown> = {}) =>
  withDerivedStatus({
    suspended: false,
    conditions: READY,
    activeReleaseRef: "release-1",
    ...overrides,
  } as { conditions?: { type: string; status: string }[]; suspended?: boolean });

describe("ProjectDashboard", () => {
  it("adds up each resource kind across every environment", async () => {
    const listApplications = vi.fn(async ({ environmentId }: { environmentId: string }) => ({
      applications:
        environmentId === "env-1" ? [application(), application()] : [application({ conditions: NOT_READY })],
    }));
    renderDashboard(createMockApiClients({ applicationAdmin: { listApplications } }));

    const row = screen.getByRole("listitem", { name: "Applications" });

    expect(await within(row).findByText("3")).toBeTruthy();
    expect(within(row).getByText("2 running")).toBeTruthy();
    expect(within(row).getByText("1 in progress")).toBeTruthy();
    expect(listApplications).toHaveBeenCalledWith({ projectId: "proj1", environmentId: "env-2" });
  });

  // Each kind's badge uses the word its list screen uses for the same state.
  it("names the states that are not serving as each list does", async () => {
    const stopped = { status: { phase: ResourcePhase.STOPPED, reason: "", message: "" } };
    const inFirst = <T,>(items: T[]) =>
      vi.fn(async ({ environmentId }: { environmentId: string }) => (environmentId === "env-1" ? items : []));
    const applications = inFirst([application({ suspended: true })]);
    const functions = inFirst([stopped]);
    const databases = inFirst([stopped]);
    renderDashboard(
      createMockApiClients({
        applicationAdmin: { listApplications: vi.fn(async (r) => ({ applications: await applications(r) })) },
        functionAdmin: { listFunctions: vi.fn(async (r) => ({ functions: await functions(r) })) },
        databaseAdmin: { listDatabases: vi.fn(async (r) => ({ databases: await databases(r) })) },
      }),
    );

    const row = (name: string) => within(screen.getByRole("listitem", { name }));
    expect(await row("Applications").findByText("1 suspended")).toBeTruthy();
    expect(await row("Functions").findByText("1 with no active version")).toBeTruthy();
    expect(await row("Databases").findByText("1 stopped")).toBeTruthy();
  });

  it("lists a failed Application with its reason and a link to its detail page", async () => {
    const failed = application({
      applicationId: "app1",
      displayName: "checkout",
      environmentId: "env-2",
      conditions: [{ type: "Degraded", status: "True", reason: "CrashLoopBackOff", message: "exit 1" }],
    });
    const listApplications = vi.fn(async ({ environmentId }: { environmentId: string }) => ({
      applications: environmentId === "env-2" ? [failed] : [],
    }));
    renderDashboard(createMockApiClients({ applicationAdmin: { listApplications } }));

    const link = await screen.findByRole("link", { name: "checkout" });

    expect(link.getAttribute("href")).toBe(`${ROUTE}/e/staging-env-2/applications/checkout-app1`);
    expect(screen.getByText("CrashLoopBackOff: exit 1")).toBeTruthy();
  });

  // ADR-0100: a service that is not enabled answers FailedPrecondition. That is a settled
  // answer, not a load failure, and must not hide the problems of the services that are on.
  it("skips Functions and Databases when their service is not enabled, and still lists the failed Application", async () => {
    const failed = application({
      applicationId: "app1",
      displayName: "checkout",
      environmentId: "env-2",
      conditions: [{ type: "Ready", status: "False", reason: "CrashLoop", message: "exit 1" }],
    });
    const listFunctions = vi.fn().mockRejectedValue(new Error('function: service "function" is not enabled'));
    const listDatabases = vi.fn().mockRejectedValue(new Error('database: service "database" is not enabled'));
    renderDashboard(
      createMockApiClients({
        projectAdmin: {
          listEnabledServices: vi
            .fn()
            .mockResolvedValue({ enabledServices: [{ serviceName: "application" }, { serviceName: "build" }] }),
        },
        applicationAdmin: {
          listApplications: vi.fn(async ({ environmentId }: { environmentId: string }) => ({
            applications: environmentId === "env-2" ? [failed] : [],
          })),
        },
        functionAdmin: { listFunctions },
        databaseAdmin: { listDatabases },
      }),
    );

    expect(await screen.findByRole("link", { name: "checkout" })).toBeTruthy();
    const resources = await screen.findByRole("region", { name: "Resources" });
    expect(within(resources).getAllByText("Not enabled")).toHaveLength(2);
    expect(within(resources).queryByRole("button", { name: "Retry" })).toBeNull();
    expect(listFunctions).not.toHaveBeenCalled();
    expect(listDatabases).not.toHaveBeenCalled();
  });

  it("breaks the problems down per Environment, each count linking to that Environment's filtered list", async () => {
    const failed = (id: string, environmentId: string) =>
      application({
        applicationId: id,
        displayName: id,
        environmentId,
        conditions: [{ type: "Degraded", status: "True", reason: "CrashLoopBackOff", message: "exit 1" }],
      });
    const listApplications = vi.fn(async ({ environmentId }: { environmentId: string }) => ({
      applications:
        environmentId === "env-1" ? [failed("a1", "env-1")] : [failed("a2", "env-2"), failed("a3", "env-2")],
    }));
    renderDashboard(createMockApiClients({ applicationAdmin: { listApplications } }));

    const row = screen.getByRole("listitem", { name: "Applications" });
    const staging = await within(row).findByRole("link", { name: "staging: 2" });
    const production = within(row).getByRole("link", { name: "production: 1" });

    expect(staging.getAttribute("href")).toBe(`${ROUTE}/e/staging-env-2/applications?f.status=failed`);
    expect(production.getAttribute("href")).toBe(`${ROUTE}/e/production-env-1/applications?f.status=failed`);
  });

  it("says nothing needs attention when every resource is healthy", async () => {
    renderDashboard(createMockApiClients());

    expect(await screen.findByText("Nothing needs attention")).toBeTruthy();
  });

  it("lists failed builds newest first with a link to the builds of their environment", async () => {
    const listBuilds = vi.fn(async ({ environmentId }: { environmentId: string }) => ({
      builds:
        environmentId === "env-1"
          ? [
              {
                buildId: "build-old",
                environmentId,
                status: buildStatus(4),
                createTime: { seconds: 10n },
                conditions: [],
              },
              {
                buildId: "build-ok",
                environmentId,
                status: buildStatus(3),
                createTime: { seconds: 900n },
                conditions: [],
              },
            ]
          : [
              {
                buildId: "build-new",
                environmentId,
                status: buildStatus(4),
                createTime: { seconds: 500n },
                conditions: [],
              },
            ],
    }));
    renderDashboard(createMockApiClients({ buildAdmin: { listBuilds } }));

    const links = await screen.findAllByRole("link", { name: /^build-/ });

    expect(links.map((link) => link.textContent)).toEqual(["build-new", "build-old"]);
    expect(links[0].getAttribute("href")).toBe(`${ROUTE}/e/staging-env-2/builds`);
  });

  it("keeps the other cards when one card fails to load and retries only that card", async () => {
    const user = userEvent.setup();
    const listAuditEvents = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({
        events: [
          {
            environmentId: "e1",
            occurTime: { seconds: 1700000000n },
            actorType: 1,
            actorId: "alice",
            action: "project.update",
            resourceType: "project",
            resourceId: "proj1",
            outcome: 1,
            sourceService: "project",
          },
        ],
        nextPageToken: "",
      });
    const clients = createMockApiClients({
      audit: { listAuditEvents },
      notification: { getUnreadCount: vi.fn().mockResolvedValue({ unreadCount: 7n }) },
    });
    renderDashboard(clients);

    const auditCard = await screen.findByRole("region", { name: "Recent audit events" });
    expect(await within(auditCard).findByRole("alert")).toBeTruthy();
    expect(await screen.findByText("7")).toBeTruthy();

    await user.click(within(auditCard).getByRole("button", { name: "Retry" }));

    expect(await within(auditCard).findByText("project.update")).toBeTruthy();
  });

  it("shows the unread notification count as a link to the notifications page", async () => {
    renderDashboard(
      createMockApiClients({ notification: { getUnreadCount: vi.fn().mockResolvedValue({ unreadCount: 4n }) } }),
    );

    const link = await screen.findByRole("link", { name: /unread notifications/i });

    expect(link.textContent).toContain("4");
    expect(link.getAttribute("href")).toBe(`${ROUTE}/notifications`);
  });

  it("shows the onboarding checklist with the next step open for an empty project", async () => {
    renderDashboard(
      createMockApiClients({ projectAdmin: { listEnvironments: vi.fn().mockResolvedValue({ environments: [] }) } }),
    );

    const list = await screen.findByRole("list", { name: "Getting started" });
    const items = within(list).getAllByRole("listitem");

    expect(items).toHaveLength(4);
    expect(within(items[0]).getByRole("link", { name: "Create an environment" }).getAttribute("href")).toBe(
      `${ROUTE}/environments`,
    );
  });

  it("tells the user a release has to be promoted, not only created", async () => {
    renderDashboard(
      createMockApiClients({
        applicationAdmin: {
          listApplications: vi.fn().mockResolvedValue({ applications: [application({ activeReleaseRef: "" })] }),
        },
        buildAdmin: {
          listBuilds: vi.fn().mockResolvedValue({
            builds: [
              {
                buildId: "b1",
                environmentId: "env-1",
                status: buildStatus(3),
                createTime: { seconds: 1n },
                conditions: [],
              },
            ],
          }),
        },
      }),
    );

    const list = await screen.findByRole("list", { name: "Getting started" });

    expect(within(list).getByRole("link", { name: "Create a release and promote it" })).toBeTruthy();
  });

  it("hides the onboarding checklist once every step is done", async () => {
    renderDashboard(
      createMockApiClients({
        applicationAdmin: { listApplications: vi.fn().mockResolvedValue({ applications: [application()] }) },
        buildAdmin: {
          listBuilds: vi.fn().mockResolvedValue({
            builds: [
              {
                buildId: "b1",
                environmentId: "env-1",
                status: buildStatus(3),
                createTime: { seconds: 1n },
                conditions: [],
              },
            ],
          }),
        },
      }),
    );

    await screen.findByRole("listitem", { name: "Applications" });

    expect(screen.queryByRole("list", { name: "Getting started" })).toBeNull();
  });

  describe("project limits", () => {
    const limit = (resource: string, used: number, max: number) => ({ resource, used, limit: max });

    it("shows how much of each Project limit is used, across the services that report one", async () => {
      renderDashboard(
        createMockApiClients({
          pubsub: {
            getLimits: vi.fn().mockResolvedValue({ limits: [limit("topics", 1, 20), limit("subscriptions", 3, 100)] }),
          },
          routing: { getLimits: vi.fn().mockResolvedValue({ limits: [limit("custom_domains", 0, 20)] }) },
          storageAdmin: { getLimits: vi.fn().mockResolvedValue({ limits: [limit("buckets", 49, 50)] }) },
        }),
      );

      const card = await screen.findByRole("region", { name: "Project limits" });

      expect(await within(card).findByText("1 / 20")).toBeTruthy();
      expect(within(card).getByText("Topics")).toBeTruthy();
      expect(within(card).getByText("3 / 100")).toBeTruthy();
      expect(within(card).getByText("0 / 20")).toBeTruthy();
      expect(within(card).getByText("49 / 50")).toBeTruthy();
    });

    it("leaves out a service that cannot report its limit instead of failing the card", async () => {
      renderDashboard(
        createMockApiClients({
          pubsub: { getLimits: vi.fn().mockRejectedValue(new Error("pubsub is not enabled")) },
          storageAdmin: { getLimits: vi.fn().mockResolvedValue({ limits: [limit("buckets", 2, 50)] }) },
        }),
      );

      const card = await screen.findByRole("region", { name: "Project limits" });

      expect(await within(card).findByText("2 / 50")).toBeTruthy();
      expect(within(card).queryByText("Topics")).toBeNull();
      expect(within(card).queryByRole("button", { name: /retry/i })).toBeNull();
    });
  });
});
