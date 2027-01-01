import { Code, ConnectError } from "@connectrpc/connect";
import { ResourcePhase, ScalingMetric } from "@minerva/api-client";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { publishNotification } from "../../lib/live-refetch";
import { renderFeature } from "../../test/render-feature";
import { ApplicationRoutes } from "./application-routes";
import { APP_ID, APP_PARAM, APPS_ROUTE, application, createMockApiClients, ENV_ID, PROJECT_ID } from "./test-fixtures";

function renderDetail(apiClients = createMockApiClients(), route = `${APPS_ROUTE}/${APP_PARAM}`) {
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
      <Routes>
        <Route
          path="/o/:org/p/:project/e/:env/applications/*"
          element={<ApplicationRoutes apiClients={apiClients} />}
        />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
  return apiClients;
}

const target = { projectId: PROJECT_ID, environmentId: ENV_ID, applicationId: APP_ID };

describe("ApplicationDetail", () => {
  it("loads the application named by the URL and shows its header", async () => {
    const apiClients = renderDetail();

    expect(await screen.findByRole("heading", { name: "web", level: 1 })).toBeTruthy();
    expect(screen.getByText("Running")).toBeTruthy();
    expect(apiClients.applicationAdmin.getApplication).toHaveBeenCalledWith(target);
  });

  it("links one tab per section, each with its own URL", async () => {
    renderDetail();

    await screen.findByRole("heading", { name: "web" });
    const tabs = screen.getByRole("navigation", { name: "Application sections" });

    const hrefs = Array.from(tabs.querySelectorAll("a")).map((a) => [a.textContent, a.getAttribute("href")]);
    expect(hrefs).toEqual([
      ["Overview", `${APPS_ROUTE}/${APP_PARAM}`],
      ["Releases", `${APPS_ROUTE}/${APP_PARAM}/releases`],
      ["Logs", `${APPS_ROUTE}/${APP_PARAM}/logs`],
      ["Metrics", `${APPS_ROUTE}/${APP_PARAM}/metrics`],
      ["Settings", `${APPS_ROUTE}/${APP_PARAM}/settings`],
    ]);
    expect(screen.getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBe("page");
  });

  it("rewrites a stale name to the canonical URL, keeping the tab", async () => {
    renderDetail(createMockApiClients(), `${APPS_ROUTE}/old-name-${APP_ID}/logs?x=1`);

    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${APPS_ROUTE}/${APP_PARAM}/logs?x=1`));
  });

  it("shows a not-found page when the application does not exist", async () => {
    const getApplication = vi.fn().mockRejectedValue(new ConnectError("gone", Code.NotFound));
    renderDetail(createMockApiClients({ applicationAdmin: { getApplication } }));

    expect(await screen.findByText("Page not found")).toBeTruthy();
  });

  it("offers a retry when the application fails to load", async () => {
    const getApplication = vi.fn().mockRejectedValueOnce(new Error("boom")).mockResolvedValue(application());
    const user = userEvent.setup();
    renderDetail(createMockApiClients({ applicationAdmin: { getApplication } }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("heading", { name: "web" })).toBeTruthy();
  });

  describe("suspend and resume", () => {
    it("suspends a running application and toasts", async () => {
      const user = userEvent.setup();
      const apiClients = renderDetail();

      await user.click(await screen.findByRole("button", { name: "Suspend" }));
      expect(apiClients.applicationAdmin.suspendApplication).not.toHaveBeenCalled();
      await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Suspend" }));

      await waitFor(() => expect(apiClients.applicationAdmin.suspendApplication).toHaveBeenCalledWith(target));
      expect(await screen.findByText("Application suspended")).toBeTruthy();
    });

    it("does not suspend when the confirmation is cancelled", async () => {
      const user = userEvent.setup();
      const apiClients = renderDetail();

      await user.click(await screen.findByRole("button", { name: "Suspend" }));
      await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

      expect(apiClients.applicationAdmin.suspendApplication).not.toHaveBeenCalled();
    });

    it("offers Resume instead of Suspend for a suspended application", async () => {
      const user = userEvent.setup();
      const apiClients = renderDetail(
        createMockApiClients({
          applicationAdmin: { getApplication: vi.fn().mockResolvedValue(application({ suspended: true })) },
        }),
      );

      expect(await screen.findByText("Suspended")).toBeTruthy();
      expect(screen.queryByRole("button", { name: "Suspend" })).toBeNull();
      await user.click(screen.getByRole("button", { name: "Resume" }));

      await waitFor(() => expect(apiClients.applicationAdmin.resumeApplication).toHaveBeenCalledWith(target));
      expect(await screen.findByText("Application resumed")).toBeTruthy();
    });

    it("toasts the server's error when suspending fails", async () => {
      const suspendApplication = vi.fn().mockRejectedValue(new Error("cluster unreachable"));
      const user = userEvent.setup();
      renderDetail(createMockApiClients({ applicationAdmin: { suspendApplication } }));

      await user.click(await screen.findByRole("button", { name: "Suspend" }));
      await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Suspend" }));

      expect(await screen.findByText(/cluster unreachable/)).toBeTruthy();
    });
  });

  describe("failed application", () => {
    const degraded = [
      { type: "Ready", status: "False", reason: "ProgressDeadlineExceeded", message: "" },
      { type: "Degraded", status: "True", reason: "CrashLoopBackOff", message: "container web exited with code 1" },
    ];

    it("explains the failure above the tabs and links to Logs and Releases", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: { getApplication: vi.fn().mockResolvedValue(application({ conditions: degraded })) },
        }),
      );

      const alert = await screen.findByRole("alert");
      expect(within(alert).getByText("web is not running")).toBeTruthy();
      expect(within(alert).getByText("Reason: CrashLoopBackOff")).toBeTruthy();
      expect(within(alert).getByText("container web exited with code 1")).toBeTruthy();
      expect(within(alert).getByRole("link", { name: "View logs" }).getAttribute("href")).toBe(
        `${APPS_ROUTE}/${APP_PARAM}/logs`,
      );
      expect(within(alert).getByRole("link", { name: "Releases and rollback" }).getAttribute("href")).toBe(
        `${APPS_ROUTE}/${APP_PARAM}/releases`,
      );
    });

    it("shows no failure alert for a healthy application", async () => {
      renderDetail();

      await screen.findByRole("heading", { name: "web", level: 1 });
      expect(screen.queryByRole("alert")).toBeNull();
    });

    it("keeps the conditions behind a disclosure, as a table", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: { getApplication: vi.fn().mockResolvedValue(application({ conditions: degraded })) },
        }),
      );

      await screen.findByText("2 conditions reported by the orchestrator");
      expect(screen.getByRole("columnheader", { name: "Reason" })).toBeTruthy();
      expect(screen.getByRole("cell", { name: "CrashLoopBackOff" })).toBeTruthy();
    });
  });

  describe("overview tab", () => {
    it("summarises endpoint, access, replicas, scaling and Git push", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: {
            getApplication: vi.fn().mockResolvedValue(
              application({
                scaling: { minReplicas: 1, maxReplicas: 3, metric: ScalingMetric.CPU, targetUtilization: 70 },
                autoBuild: { enabled: true, url: "https://github.com/acme/web.git", branch: "main" },
                conditions: [{ type: "Ready", status: "True", reason: "AllReplicasReady", message: "" }],
              }),
            ),
          },
        }),
      );

      expect(await screen.findByText("1–3 replicas, CPU 70%")).toBeTruthy();
      expect(screen.getAllByRole("link", { name: "https://web-abc123.apps.example.com" })).toHaveLength(2);
      expect(screen.getByText("1–3 replicas, CPU 70%")).toBeTruthy();
      expect(screen.getByText("On: https://github.com/acme/web.git (main)")).toBeTruthy();
      expect(screen.getByText(/AllReplicasReady/)).toBeTruthy();
    });

    it("shows the active release, linking to the Releases tab", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: {
            getApplication: vi.fn().mockResolvedValue(
              application({
                activeReleaseRef: "aaaaaaaa-1111-4111-8111-111111111111",
                currentReleaseRef: "aaaaaaaa-1111-4111-8111-111111111111",
              }),
            ),
          },
        }),
      );

      const link = await screen.findByRole("link", { name: "aaaaaaaa" });
      expect(link.getAttribute("href")).toMatch(/\/releases$/);
      expect(screen.queryByText(/Rolling out/)).toBeNull();
    });

    it("says a release is rolling out while the orchestrator has not applied the active one", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: {
            getApplication: vi.fn().mockResolvedValue(
              application({
                activeReleaseRef: "bbbbbbbb-2222-4222-8222-222222222222",
                currentReleaseRef: "aaaaaaaa-1111-4111-8111-111111111111",
              }),
            ),
          },
        }),
      );

      expect(await screen.findByText(/Rolling out/)).toBeTruthy();
      expect(screen.getByRole("link", { name: "bbbbbbbb" })).toBeTruthy();
    });

    it("says the release waits for resume, not that it is rolling out, while the application is suspended", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: {
            getApplication: vi.fn().mockResolvedValue(
              application({
                suspended: true,
                activeReleaseRef: "bbbbbbbb-2222-4222-8222-222222222222",
                currentReleaseRef: "aaaaaaaa-1111-4111-8111-111111111111",
              }),
            ),
          },
        }),
      );

      expect(await screen.findByText(/Suspended: applies when the application is resumed/)).toBeTruthy();
      expect(screen.queryByText(/Rolling out/)).toBeNull();
    });

    it("says nothing is deployed when there is no active release", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: {
            getApplication: vi.fn().mockResolvedValue(application({ activeReleaseRef: "", currentReleaseRef: "" })),
          },
        }),
      );

      expect(await screen.findByText("Not deployed yet")).toBeTruthy();
    });

    it("says so when scaling is not configured and there is no endpoint", async () => {
      renderDetail(
        createMockApiClients({
          applicationAdmin: { getApplication: vi.fn().mockResolvedValue(application({ hostname: "" })) },
        }),
      );

      expect(await screen.findByText("No public endpoint")).toBeTruthy();
      expect(screen.getByText("Not configured")).toBeTruthy();
    });
  });

  it("lists this application's releases in the Releases tab, with a link to create one", async () => {
    const apiClients = createMockApiClients({
      releaseAdmin: {
        listReleases: vi.fn().mockResolvedValue({
          releases: [
            {
              releaseId: "rel-1",
              buildId: "bld-1",
              phase: 3,
              trafficPercentage: 100,
              rolloutStrategy: { type: 1 },
              conditions: [],
              createTime: { seconds: 1_700_000_000n, nanos: 0 },
            },
          ],
        }),
        promoteRelease: vi.fn(),
        rollbackRelease: vi.fn(),
      },
      buildAdmin: {
        listBuilds: vi.fn().mockResolvedValue({
          builds: [{ buildId: "bld-1", resolvedCommit: "0123456789abcdef", conditions: [] }],
        }),
      },
    });
    renderDetail(apiClients, `${APPS_ROUTE}/${APP_PARAM}/releases`);

    expect(await screen.findByText("rel-1")).toBeTruthy();
    expect(await screen.findByText("0123456")).toBeTruthy();
    expect(apiClients.releaseAdmin.listReleases).toHaveBeenCalledWith({ ...target, applicationId: APP_ID });
    const link = screen.getByRole("link", { name: "Create a release" });
    expect(link.getAttribute("href")).toBe(`/o/acme-o1/p/web-p1/e/${`production-${ENV_ID}`}/releases?app=${APP_ID}`);
  });

  it("shows the logs of the application on the logs tab", async () => {
    const apiClients = renderDetail(createMockApiClients(), `${APPS_ROUTE}/${APP_PARAM}/logs`);

    expect(await screen.findByRole("region", { name: "Logs" })).toBeTruthy();
    await waitFor(() =>
      expect(apiClients.workloadObs.getWorkloadLogs).toHaveBeenCalledWith(
        expect.objectContaining({ projectId: PROJECT_ID, environmentId: ENV_ID, workloadId: APP_ID }),
        expect.anything(),
      ),
    );
  });

  it("shows the metrics of the application on the metrics tab", async () => {
    const apiClients = renderDetail(createMockApiClients(), `${APPS_ROUTE}/${APP_PARAM}/metrics`);

    expect(await screen.findByRole("region", { name: "Metrics" })).toBeTruthy();
    await waitFor(() =>
      expect(apiClients.workloadObs.getWorkloadMetrics).toHaveBeenCalledWith(
        expect.objectContaining({ projectId: PROJECT_ID, environmentId: ENV_ID, workloadId: APP_ID }),
      ),
    );
  });

  describe("live refresh (ADR-0102)", () => {
    it("refetches when a notification names the application", async () => {
      const apiClients = renderDetail();
      await screen.findByRole("heading", { name: "web" });

      act(() => publishNotification({ application_id: APP_ID }));

      await waitFor(() => expect(apiClients.applicationAdmin.getApplication).toHaveBeenCalledTimes(2));
    });

    it("does not poll a suspended application whose Ready condition is False", async () => {
      const getApplication = vi.fn().mockResolvedValue(
        application({
          suspended: true,
          conditions: [{ type: "Ready", status: "False", reason: "Suspended", message: "" }],
        }),
      );
      renderDetail(createMockApiClients({ applicationAdmin: { getApplication } }));
      await screen.findByRole("heading", { name: "web" });

      await new Promise((r) => setTimeout(r, 1500));

      expect(getApplication).toHaveBeenCalledTimes(1);
    });
  });
  describe("analyze failure", () => {
    const notReady = [{ type: "Ready", status: "False", reason: "CrashLoop", message: "" }];

    function renderWithAi(app: Record<string, unknown>, ai: Record<string, unknown>) {
      const clients = createMockApiClients({
        applicationAdmin: { getApplication: vi.fn().mockResolvedValue(application(app)) },
      });
      (clients as unknown as { ai: unknown }).ai = ai;
      return renderDetail(clients);
    }

    it("offers Analyze for an application whose Ready condition is False when AI is available", async () => {
      renderWithAi(
        { conditions: notReady },
        { getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }) },
      );

      expect(await screen.findByRole("button", { name: "Analyze cause" })).toBeTruthy();
    });

    it("hides Analyze for a healthy application", async () => {
      renderWithAi({}, { getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }) });
      await screen.findByRole("heading", { name: "web" });

      await waitFor(() => expect(screen.queryByRole("button", { name: "Analyze cause" })).toBeNull());
    });

    it("hides Analyze for a suspended application", async () => {
      renderWithAi(
        { suspended: true, conditions: notReady },
        { getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }) },
      );
      await screen.findByRole("heading", { name: "web" });

      await waitFor(() => expect(screen.queryByRole("button", { name: "Analyze cause" })).toBeNull());
    });

    it("hides Analyze when no AI credential resolves", async () => {
      renderWithAi(
        { conditions: notReady },
        { getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: false }) },
      );
      await screen.findByRole("heading", { name: "web" });

      await waitFor(() => expect(screen.queryByRole("button", { name: "Analyze cause" })).toBeNull());
    });

    it("analyzes the application and shows the diagnosis", async () => {
      const analyzeFailure = vi.fn().mockResolvedValue({
        status: { phase: ResourcePhase.AVAILABLE },
        result: {
          case: "analysis",
          value: {
            summary: "Crash loop on startup",
            probableCause: "",
            evidence: [],
            suggestions: [],
          },
        },
      });
      renderWithAi(
        { conditions: notReady },
        { getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }), analyzeFailure },
      );

      await userEvent.setup().click(await screen.findByRole("button", { name: "Analyze cause" }));

      expect(await screen.findByText("Crash loop on startup")).toBeTruthy();
      expect(analyzeFailure).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        environmentId: ENV_ID,
        target: { case: "applicationId", value: APP_ID },
      });
    });
  });
});
