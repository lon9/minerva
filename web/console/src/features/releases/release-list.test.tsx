import type { ApiClients } from "@minerva/api-client";
import { ResourcePhase } from "@minerva/api-client";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { publishNotification } from "../../lib/live-refetch";
import { renderFeature } from "../../test/render-feature";
import { releaseStatus } from "../../test/status-fixtures";
import { ReleaseList } from "./release-list";

const ENVIRONMENTS = [{ environmentId: "env-1", projectId: "project-1", name: "production" }];
const APPLICATIONS = [
  { applicationId: "app-1", displayName: "web", hostname: "web-abc123.apps.example.com" },
  { applicationId: "app-2", displayName: "worker", hostname: "" },
];

function createMockApiClients(): ApiClients {
  return {
    iamAdmin: {} as any,
    iamAuthz: {} as any,
    audit: {} as any,
    notification: {} as any,
    organizationAdmin: {} as any,
    buildAdmin: { listBuilds: vi.fn().mockResolvedValue({ builds: [] }) } as any,
    projectAdmin: {
      listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }),
    } as any,
    applicationAdmin: {
      listApplications: vi.fn().mockResolvedValue({ applications: APPLICATIONS }),
    } as any,
    releaseAdmin: {
      listReleases: vi.fn().mockResolvedValue({ releases: [] }),
      promoteRelease: vi.fn().mockResolvedValue({}),
      rollbackRelease: vi.fn().mockResolvedValue({}),
    } as any,
  };
}

function renderWithProviders(component: React.ReactElement, route = "/?app=app-1") {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1" environmentId="env-1">
      {component}
    </CurrentProjectProvider>,
    { route },
  );
}

async function chooseApplication(name: string) {
  await userEvent.click(await screen.findByRole("combobox", { name: "Application" }));
  await userEvent.click(await screen.findByRole("option", { name }));
}

const release = (overrides: Record<string, unknown> = {}) => ({
  releaseId: "rel-1",
  projectId: "project-1",
  environmentId: "env-1",
  applicationId: "app-1",
  buildId: "build-1",
  status: releaseStatus(3), // RELEASE_PHASE_ACTIVE
  trafficPercentage: 100,
  rolloutStrategy: { type: 1 },
  conditions: [],
  ...overrides,
});

/** The finished run the RPC answers with. */
const analysisRun = (value: object) => ({
  status: { phase: ResourcePhase.AVAILABLE },
  result: { case: "analysis", value },
});

describe("ReleaseList", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("puts the Phase column before Created so it stays visible when the table scrolls sideways", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({ releases: [release()] });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    await screen.findByText("rel-1");
    const headers = within(screen.getByRole("table")).getAllByRole("columnheader");
    expect(headers[0]?.textContent).toBe("Phase");
  });

  it("narrows the releases to one state", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi
      .fn()
      .mockResolvedValue({ releases: [release(), release({ releaseId: "rel-2", status: releaseStatus(5) })] });
    renderWithProviders(<ReleaseList apiClients={clients} />);
    await screen.findByText("rel-1");

    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Phase" }), "failed");

    expect(screen.queryByText("rel-1")).toBeNull();
    expect(screen.getByText("rel-2")).toBeTruthy();
  });

  it("lists the releases of the first application with phase, build and traffic", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({ releases: [release()] });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    expect(await screen.findByText("rel-1")).toBeTruthy();
    expect(within(screen.getByRole("table")).getByText("Active")).toBeTruthy();
    expect(screen.getByText("build-1")).toBeTruthy();
    expect(screen.getByText("100%")).toBeTruthy();
    expect(clients.releaseAdmin.listReleases).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
      applicationId: "app-1",
    });
  });

  it("pages through releases with the Next button using the server's cursor", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi
      .fn()
      .mockResolvedValueOnce({ releases: [release({ releaseId: "rel-p1" })], nextPageToken: "page-2" })
      .mockResolvedValueOnce({ releases: [release({ releaseId: "rel-p2" })], nextPageToken: "" });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    expect(await screen.findByText("rel-p1")).toBeTruthy();
    expect(screen.queryByText("rel-p2")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Next page" }));

    expect(await screen.findByText("rel-p2")).toBeTruthy();
    expect(clients.releaseAdmin.listReleases).toHaveBeenLastCalledWith(
      expect.objectContaining({ applicationId: "app-1", pageToken: "page-2" }),
    );
    expect((screen.getByRole("button", { name: "Next page" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows the build as its commit and when the release was created", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({
      releases: [release({ createTime: { seconds: 1_700_000_000n, nanos: 0 } })],
    });
    clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
      builds: [{ buildId: "build-1", resolvedCommit: "0123456789abcdef", conditions: [] }],
    });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    expect(await screen.findByText("0123456")).toBeTruthy();
    expect(screen.queryByText("build-1")).toBeNull();
    expect(document.querySelector("time")?.getAttribute("datetime")).toBe("2023-11-14T22:13:20.000Z");
    expect(clients.buildAdmin.listBuilds).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
      applicationId: "app-1",
    });
  });

  it("links to the selected application's public URL", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({ releases: [release()] });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    const link = await screen.findByRole("link", { name: "https://web-abc123.apps.example.com" });
    expect(link.getAttribute("href")).toBe("https://web-abc123.apps.example.com");
  });

  it("shows no URL for a worker application, which has no hostname", async () => {
    const clients = createMockApiClients();
    renderWithProviders(<ReleaseList apiClients={clients} />);
    await screen.findByRole("link", { name: /web-abc123/ });

    await chooseApplication("worker");

    await waitFor(() => expect(screen.queryByRole("link")).toBeNull());
  });

  it("shows the canary rollout progress of a rolling-out release", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({
      releases: [
        release({ status: releaseStatus(2), trafficPercentage: 25, rolloutStrategy: { type: 2, canarySteps: [] } }),
      ],
    });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    expect(await within(await screen.findByRole("table")).findByText("Rolling out")).toBeTruthy();
    expect(screen.getByRole("cell", { name: "Canary" })).toBeTruthy();
    expect(screen.getByText("25%")).toBeTruthy();
  });

  describe("canary steps", () => {
    const canary = (overrides: Record<string, unknown> = {}) =>
      release({
        status: releaseStatus(2),
        trafficPercentage: 25,
        rolloutStrategy: {
          type: 2,
          canarySteps: [{ weight: 10 }, { weight: 25 }, { weight: 50 }, { weight: 100 }],
          analysis: { enabled: true, profile: "success-rate" },
        },
        ...overrides,
      });

    async function renderRelease(overrides: Record<string, unknown> = {}) {
      const clients = createMockApiClients();
      clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({ releases: [canary(overrides)] });
      renderWithProviders(<ReleaseList apiClients={clients} />);
      await screen.findByText("rel-1");
    }

    it("marks passed, current and upcoming steps of a rolling-out canary", async () => {
      await renderRelease();

      expect(screen.getByText("10% (done)")).toBeTruthy();
      expect(screen.getByText("25% (current)")).toBeTruthy();
      expect(screen.getByText("50% (pending)")).toBeTruthy();
      expect(screen.getByText("100% (pending)")).toBeTruthy();
    });

    it("marks every step done once the canary release is active", async () => {
      await renderRelease({ status: releaseStatus(3), trafficPercentage: 100 });

      expect(screen.getAllByText(/\(done\)$/)).toHaveLength(4);
    });

    it("lists the planned steps without progress before the release is promoted", async () => {
      await renderRelease({ status: releaseStatus(1), trafficPercentage: 0 });

      expect(screen.getByText("10%")).toBeTruthy();
      expect(screen.getByText("50%")).toBeTruthy();
      expect(screen.queryByText(/\(done\)|\(current\)|\(pending\)/)).toBeNull();
    });

    it("shows the analysis profile when analysis is enabled", async () => {
      await renderRelease();

      expect(screen.getByText("Analysis: success-rate")).toBeTruthy();
    });

    it("shows no steps for a rolling update", async () => {
      const clients = createMockApiClients();
      clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({ releases: [release()] });
      renderWithProviders(<ReleaseList apiClients={clients} />);
      await screen.findByText("rel-1");

      expect(screen.queryByText(/\d+%$/, { selector: "li" })).toBeNull();
    });
  });

  it("shows the failure reason of a failed release", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({
      releases: [
        release({
          status: releaseStatus(5, "NonRootRequired", "image runs as root"),
          conditions: [
            { type: "Available", status: "False", reason: "NonRootRequired", message: "image runs as root" },
          ],
        }),
      ],
    });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    expect(await within(await screen.findByRole("table")).findByText("Failed")).toBeTruthy();
    expect(screen.getByText(/NonRootRequired/)).toBeTruthy();
  });

  it("lists the releases of another application once it is selected", async () => {
    const clients = createMockApiClients();

    renderWithProviders(<ReleaseList apiClients={clients} />);
    await chooseApplication("worker");

    await waitFor(() =>
      expect(clients.releaseAdmin.listReleases).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        applicationId: "app-2",
      }),
    );
  });

  it("promotes a pending release", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi
      .fn()
      .mockResolvedValue({ releases: [release({ releaseId: "rel-2", status: releaseStatus(1) })] });

    renderWithProviders(<ReleaseList apiClients={clients} />);
    fireEvent.click(await screen.findByRole("button", { name: "Promote" }));

    await waitFor(() =>
      expect(clients.releaseAdmin.promoteRelease).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        releaseId: "rel-2",
      }),
    );
  });

  it("rolls back to a superseded release", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi
      .fn()
      .mockResolvedValue({ releases: [release({ releaseId: "rel-0", status: releaseStatus(4) })] });

    renderWithProviders(<ReleaseList apiClients={clients} />);
    fireEvent.click(await screen.findByRole("button", { name: "Rollback" }));

    await waitFor(() =>
      expect(clients.releaseAdmin.rollbackRelease).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        releaseId: "rel-0",
      }),
    );
  });

  it("offers no action on the active release", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({ releases: [release()] });

    renderWithProviders(<ReleaseList apiClients={clients} />);
    await screen.findByText("rel-1");

    expect(screen.queryByRole("button", { name: "Promote" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Rollback" })).toBeNull();
  });

  it("shows the server's error when promoting fails", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi
      .fn()
      .mockResolvedValue({ releases: [release({ status: releaseStatus(1) })] });
    clients.releaseAdmin.promoteRelease = vi.fn().mockRejectedValue(new Error("release is not promotable"));

    renderWithProviders(<ReleaseList apiClients={clients} />);
    fireEvent.click(await screen.findByRole("button", { name: "Promote" }));

    expect(await screen.findByText(/release is not promotable/i)).toBeTruthy();
  });

  it("shows an empty state when the application has no releases", async () => {
    renderWithProviders(<ReleaseList apiClients={createMockApiClients()} />);

    expect(await screen.findByText(/no releases/i)).toBeTruthy();
  });

  it("says so when the environment has no applications", async () => {
    const clients = createMockApiClients();
    clients.applicationAdmin.listApplications = vi.fn().mockResolvedValue({ applications: [] });

    renderWithProviders(<ReleaseList apiClients={clients} />);

    expect(await screen.findByText(/no applications/i)).toBeTruthy();
    expect(clients.releaseAdmin.listReleases).not.toHaveBeenCalled();
  });

  it("offers a retry when the list fails to load", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi
      .fn()
      .mockRejectedValueOnce(new Error("permission denied"))
      .mockResolvedValue({ releases: [release()] });
    renderWithProviders(<ReleaseList apiClients={clients} />);

    await userEvent.setup().click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("rel-1")).toBeTruthy();
  });

  it("selects the application named by the ?app= query param", async () => {
    const clients = createMockApiClients();

    renderWithProviders(<ReleaseList apiClients={clients} />, "/?app=app-2");

    await waitFor(() =>
      expect(clients.releaseAdmin.listReleases).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        applicationId: "app-2",
      }),
    );
    expect(clients.releaseAdmin.listReleases).not.toHaveBeenCalledWith(
      expect.objectContaining({ applicationId: "app-1" }),
    );
  });

  it("keeps the chosen application in the URL so the link can be shared", async () => {
    renderWithProviders(<ReleaseList apiClients={createMockApiClients()} />);

    await chooseApplication("worker");

    await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("app=app-2"));
  });

  it("lists the releases of every application when ?app= names none of them", async () => {
    const clients = createMockApiClients();

    renderWithProviders(<ReleaseList apiClients={clients} />, "/?app=gone");

    await waitFor(() => {
      expect(clients.releaseAdmin.listReleases).toHaveBeenCalledWith(
        expect.objectContaining({ applicationId: "app-1" }),
      );
      expect(clients.releaseAdmin.listReleases).toHaveBeenCalledWith(
        expect.objectContaining({ applicationId: "app-2" }),
      );
    });
  });

  describe("across applications", () => {
    function clientsWithOneReleasePerApplication(): ApiClients {
      const clients = createMockApiClients();
      clients.releaseAdmin.listReleases = vi
        .fn()
        .mockImplementation(async ({ applicationId }: { applicationId: string }) => ({
          releases:
            applicationId === "app-1"
              ? [release()]
              : [release({ releaseId: "rel-2", applicationId: "app-2", buildId: "build-2" })],
        }));
      return clients;
    }

    it("lists every application's releases with the application's name by default", async () => {
      renderWithProviders(<ReleaseList apiClients={clientsWithOneReleasePerApplication()} />, "/");

      expect(await screen.findByText("rel-1")).toBeTruthy();
      expect(screen.getByText("rel-2")).toBeTruthy();
      const rows = screen.getAllByRole("row");
      expect(within(rows.find((row) => row.textContent?.includes("rel-1"))!).getByText("web")).toBeTruthy();
      expect(within(rows.find((row) => row.textContent?.includes("rel-2"))!).getByText("worker")).toBeTruthy();
    });

    it("returns to every application when All applications is chosen", async () => {
      renderWithProviders(<ReleaseList apiClients={clientsWithOneReleasePerApplication()} />, "/?app=app-2");
      await screen.findByText("rel-2");
      expect(screen.queryByText("rel-1")).toBeNull();

      await chooseApplication("All applications");

      expect(await screen.findByText("rel-1")).toBeTruthy();
      expect(screen.getByText("rel-2")).toBeTruthy();
    });

    it("shows no Application column once one application is chosen", async () => {
      renderWithProviders(<ReleaseList apiClients={clientsWithOneReleasePerApplication()} />, "/?app=app-1");
      await screen.findByText("rel-1");

      expect(screen.queryByRole("columnheader", { name: "Application" })).toBeNull();
    });

    it("asks which application to release when none is chosen", async () => {
      const clients = clientsWithOneReleasePerApplication();
      (clients as any).configAdmin = { listConfigRevisions: vi.fn().mockResolvedValue({ configRevisions: [] }) };
      const user = userEvent.setup();
      renderWithProviders(<ReleaseList apiClients={clients} />, "/");
      await screen.findByText("rel-1");

      await user.click(screen.getByRole("button", { name: "Create release" }));
      const dialog = await screen.findByRole("dialog");
      await user.click(within(dialog).getByRole("combobox", { name: "Application" }));
      await user.click(await screen.findByRole("option", { name: "worker" }));

      await waitFor(() =>
        expect(clients.buildAdmin.listBuilds).toHaveBeenCalledWith(expect.objectContaining({ applicationId: "app-2" })),
      );
    });
  });

  it("filters the table by the ?q= query param", async () => {
    const clients = createMockApiClients();
    clients.releaseAdmin.listReleases = vi
      .fn()
      .mockResolvedValue({ releases: [release(), release({ releaseId: "rel-2", buildId: "build-2" })] });
    renderWithProviders(<ReleaseList apiClients={clients} />, "/?app=app-1&q=rel-2");

    expect(await screen.findByText("rel-2")).toBeTruthy();
    expect(screen.queryByText("rel-1")).toBeNull();
  });

  it("creates a release from the dialog and closes it", async () => {
    const clients = createMockApiClients();
    clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
      builds: [
        {
          buildId: "build-1",
          status: releaseStatus(3),
          imageRef: "reg/web@sha256:abc",
          resolvedCommit: "0123456789abcdef",
        },
      ],
    });
    clients.releaseAdmin.createRelease = vi.fn().mockResolvedValue({ releaseId: "rel-9" });
    (clients as any).configAdmin = { listConfigRevisions: vi.fn().mockResolvedValue({ configRevisions: [] }) };
    const user = userEvent.setup();
    renderWithProviders(<ReleaseList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Create release" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeTruthy();
    await user.click(within(dialog).getByRole("combobox", { name: "Build" }));
    await user.click(await screen.findByRole("option", { name: /0123456/ }));
    await user.click(within(dialog).getByRole("button", { name: "Create release" }));

    expect(await screen.findByText("Release created")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(clients.releaseAdmin.createRelease).toHaveBeenCalledTimes(1);
  });

  describe("live refresh (ADR-0102)", () => {
    it("refetches when a rollout notification arrives for a listed release", async () => {
      const clients = createMockApiClients();
      clients.releaseAdmin.listReleases = vi
        .fn()
        .mockResolvedValueOnce({ releases: [release({ status: releaseStatus(2) })] }) // ROLLING_OUT
        .mockResolvedValue({ releases: [release({ status: releaseStatus(3) })] });
      renderWithProviders(<ReleaseList apiClients={clients} />);
      expect(await within(await screen.findByRole("table")).findByText("Rolling out")).toBeTruthy();

      act(() => publishNotification({ application_id: "app-1", release_id: "rel-1" }));

      expect(await within(await screen.findByRole("table")).findByText("Active")).toBeTruthy();
    });

    it("keeps polling while a release is non-terminal and stops once Active", async () => {
      const clients = createMockApiClients();
      clients.releaseAdmin.listReleases = vi
        .fn()
        .mockResolvedValueOnce({ releases: [release({ status: releaseStatus(1) })] }) // PENDING
        .mockResolvedValue({ releases: [release({ status: releaseStatus(3) })] });
      renderWithProviders(<ReleaseList apiClients={clients} />);

      expect(await within(await screen.findByRole("table")).findByText("Active", {}, { timeout: 3000 })).toBeTruthy();
      expect(clients.releaseAdmin.listReleases).toHaveBeenCalledTimes(2);
    });
  });

  describe("analyze failure", () => {
    function renderWithAi(ai: Record<string, unknown>, releases = [release({ status: releaseStatus(5) })]) {
      const clients = createMockApiClients();
      clients.releaseAdmin.listReleases = vi.fn().mockResolvedValue({ releases });
      (clients as unknown as { ai: unknown }).ai = ai;
      renderWithProviders(<ReleaseList apiClients={clients} />);
      return clients;
    }

    it("offers Analyze only for a failed release when AI is available", async () => {
      renderWithAi({ getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }) }, [
        release({ status: releaseStatus(5) }),
        release({ releaseId: "rel-2", status: releaseStatus(3) }),
      ]);
      await screen.findByText("rel-2");

      expect(await screen.findAllByRole("button", { name: "Analyze cause" })).toHaveLength(1);
    });

    it("hides Analyze when no AI credential resolves", async () => {
      renderWithAi({ getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: false }) });
      await screen.findByText("rel-1");

      await waitFor(() => expect(screen.queryByRole("button", { name: "Analyze cause" })).toBeNull());
    });

    it("runs the analysis for the release and shows the diagnosis", async () => {
      const analyzeFailure = vi.fn().mockResolvedValue(
        analysisRun({
          summary: "The pod was OOM killed",
          probableCause: "",
          evidence: [],
          suggestions: ["Raise the memory limit"],
        }),
      );
      renderWithAi({
        getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }),
        analyzeFailure,
      });

      await userEvent.setup().click(await screen.findByRole("button", { name: "Analyze cause" }));

      expect(await screen.findByText("The pod was OOM killed")).toBeTruthy();
      expect(analyzeFailure).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        target: { case: "releaseId", value: "rel-1" },
      });
    });
  });
});
