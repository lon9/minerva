import type { ApiClients } from "@minerva/api-client";
import { ResourcePhase, type ResourceStatus } from "@minerva/api-client";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { publishNotification, publishReconnect } from "../../lib/live-refetch";
import { renderFeature } from "../../test/render-feature";
import { buildStatus } from "../../test/status-fixtures";
import { BuildList } from "./build-list";

const ENVIRONMENTS = [{ environmentId: "env-1", projectId: "project-1", name: "production" }];

function createMockApiClients(): ApiClients {
  return {
    iamAdmin: {} as any,
    iamAuthz: {} as any,
    audit: {} as any,
    notification: {} as any,
    organizationAdmin: {} as any,
    applicationAdmin: { listApplications: vi.fn().mockResolvedValue({ applications: [] }) } as any,
    projectAdmin: {
      listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }),
    } as any,
    releaseAdmin: {} as any,
    buildAdmin: {
      listBuilds: vi.fn().mockResolvedValue({ builds: [] }),
    } as any,
  };
}

function renderWithProviders(component: React.ReactElement, route = "/") {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1" environmentId="env-1">
      {component}
    </CurrentProjectProvider>,
    { route },
  );
}

const build = (overrides: Record<string, unknown> = {}) => ({
  buildId: "build-1",
  projectId: "project-1",
  environmentId: "env-1",
  applicationId: "app-1",
  status: buildStatus(3), // BUILD_PHASE_SUCCEEDED
  imageRef: "registry.example.com/project-1/web@sha256:abc",
  resolvedCommit: "0123456789abcdef",
  conditions: [],
  ...overrides,
});

/** The finished run the RPC answers with. */
const analysisRun = (value: object) => ({
  status: { phase: ResourcePhase.AVAILABLE },
  result: { case: "analysis", value },
});

describe("BuildList", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("lists the builds of the first environment with phase, image and short commit", async () => {
    const clients = createMockApiClients();
    clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({ builds: [build()] });

    renderWithProviders(<BuildList apiClients={clients} />);

    expect(await screen.findByText("build-1")).toBeTruthy();
    expect(screen.getByText("Succeeded")).toBeTruthy();
    expect(screen.getByText("registry.example.com/project-1/web@sha256:abc")).toBeTruthy();
    expect(screen.getByText("0123456")).toBeTruthy();
    expect(clients.buildAdmin.listBuilds).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
    });
  });

  it("keeps a long image reference on one line and exposes the full value as a tooltip", async () => {
    const clients = createMockApiClients();
    const imageRef =
      "zot.registry.svc.cluster.local:5000/41b3f443-a0d6-4fd3-a20e-a83f52719b47/app-ex5rzrbeyr@sha256:c4cb91426708f68e0ec0cabc7b468ab0a6c7e9fd4d1918047c5a6585d29bdedc";
    clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({ builds: [build({ imageRef })] });

    renderWithProviders(<BuildList apiClients={clients} />);

    const cell = await screen.findByText(imageRef);
    expect(cell.getAttribute("title")).toBe(imageRef);
    expect(cell.className).toContain("truncate");
  });

  it("pages through builds with the Next button using the server's cursor", async () => {
    const clients = createMockApiClients();
    clients.buildAdmin.listBuilds = vi
      .fn()
      .mockResolvedValueOnce({ builds: [build({ buildId: "bld-p1" })], nextPageToken: "page-2" })
      .mockResolvedValueOnce({ builds: [build({ buildId: "bld-p2" })], nextPageToken: "" });

    renderWithProviders(<BuildList apiClients={clients} />);

    expect(await screen.findByText("bld-p1")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Next page" }));

    expect(await screen.findByText("bld-p2")).toBeTruthy();
    expect(clients.buildAdmin.listBuilds).toHaveBeenLastCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
      pageToken: "page-2",
    });
  });

  it("names the application, shortens the id and shows when the build started and how long it took", async () => {
    const clients = createMockApiClients();
    clients.applicationAdmin.listApplications = vi
      .fn()
      .mockResolvedValue({ applications: [{ applicationId: "app-1", displayName: "storefront" }] });
    clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
      builds: [
        build({
          buildId: "7c9e6679-7425-40de-944b-e07fc1f90ae7",
          startTime: { seconds: 1_700_000_000n, nanos: 0 },
          completionTime: { seconds: 1_700_000_125n, nanos: 0 },
        }),
      ],
    });

    renderWithProviders(<BuildList apiClients={clients} />);

    const table = within(await screen.findByRole("table"));
    expect(await table.findByText("storefront")).toBeTruthy();
    expect(screen.getByText("7c9e6679").getAttribute("title")).toBe("7c9e6679-7425-40de-944b-e07fc1f90ae7");
    expect(screen.queryByText("7c9e6679-7425-40de-944b-e07fc1f90ae7")).toBeNull();
    expect(screen.getByText("2m 05s")).toBeTruthy();
    expect(document.querySelector("time")?.getAttribute("datetime")).toBe("2023-11-14T22:13:20.000Z");
  });

  it("narrows the list to one application through the URL", async () => {
    const clients = createMockApiClients();
    clients.applicationAdmin.listApplications = vi.fn().mockResolvedValue({
      applications: [
        { applicationId: "app-1", displayName: "storefront" },
        { applicationId: "app-2", displayName: "worker" },
      ],
    });
    clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
      builds: [build({ buildId: "b-1" }), build({ buildId: "b-2", applicationId: "app-2" })],
    });

    renderWithProviders(<BuildList apiClients={clients} />, "/?f.app=app-2");

    expect(await screen.findByText("b-2")).toBeTruthy();
    expect(screen.queryByText("b-1")).toBeNull();
  });

  it("shows the failure reason of a failed build", async () => {
    const clients = createMockApiClients();
    clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
      builds: [
        build({
          status: buildStatus(4, "QuotaExceeded", "exceeded quota"),
          imageRef: "",
          conditions: [{ type: "Succeeded", status: "False", reason: "QuotaExceeded", message: "exceeded quota" }],
        }),
      ],
    });

    renderWithProviders(<BuildList apiClients={clients} />);

    expect(await screen.findByText("Failed")).toBeTruthy();
    expect(screen.getByText(/QuotaExceeded/)).toBeTruthy();
  });

  it("shows an empty state when there are no builds", async () => {
    renderWithProviders(<BuildList apiClients={createMockApiClients()} />);

    expect(await screen.findByText(/no builds/i)).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const clients = createMockApiClients();
    clients.buildAdmin.listBuilds = vi
      .fn()
      .mockRejectedValueOnce(new Error("permission denied"))
      .mockResolvedValue({ builds: [build()] });
    renderWithProviders(<BuildList apiClients={clients} />);

    await userEvent.setup().click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("build-1")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const clients = createMockApiClients();
    clients.buildAdmin.listBuilds = vi
      .fn()
      .mockResolvedValue({ builds: [build(), build({ buildId: "build-2", imageRef: "registry.example.com/other" })] });
    renderWithProviders(<BuildList apiClients={clients} />, "/?q=other");

    expect(await screen.findByText("build-2")).toBeTruthy();
    expect(screen.queryByText("build-1")).toBeNull();
  });

  it("opens the trigger dialog and closes it after a build starts", async () => {
    const clients = createMockApiClients();
    clients.buildAdmin.triggerBuild = vi.fn().mockResolvedValue({ buildId: "build-9" });
    const user = userEvent.setup();
    renderWithProviders(<BuildList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Trigger build" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Git URL"), "https://example.com/web.git");
    await user.click(within(dialog).getByRole("button", { name: "Trigger build" }));

    expect(await screen.findByText("Build started")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(clients.buildAdmin.triggerBuild).toHaveBeenCalledTimes(1);
  });
  describe("logs", () => {
    async function renderWithLogs(getBuildLogs: ReturnType<typeof vi.fn>, overrides: Record<string, unknown> = {}) {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
        builds: [build({ logsRef: "s3://sys-build-logs/ns/build-1.log", ...overrides })],
      });
      clients.buildAdmin.getBuildLogs = getBuildLogs;
      renderWithProviders(<BuildList apiClients={clients} />);
      await screen.findByText("build-1");
      return clients;
    }

    it("offers Logs only for a build whose log has been archived", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
        builds: [build({ logsRef: "" }), build({ buildId: "build-2", logsRef: "s3://b/k" })],
      });

      renderWithProviders(<BuildList apiClients={clients} />);
      await screen.findByText("build-2");

      expect(screen.getAllByRole("button", { name: "Logs" })).toHaveLength(1);
    });

    it("fetches and shows the log of the build when Logs is clicked", async () => {
      const getBuildLogs = vi.fn().mockResolvedValue({ content: "==> build <==\nstep 1\n" });
      const clients = await renderWithLogs(getBuildLogs);

      await userEvent.setup().click(screen.getByRole("button", { name: "Logs" }));

      expect(await screen.findByText(/step 1/)).toBeTruthy();
      expect(clients.buildAdmin.getBuildLogs).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        buildId: "build-1",
      });
    });

    it("shows a coloured log without its escape sequences", async () => {
      const getBuildLogs = vi.fn().mockResolvedValue({ content: "\u001b[31;1mERROR: \u001b[0mfailed to build" });
      await renderWithLogs(getBuildLogs);

      await userEvent.setup().click(screen.getByRole("button", { name: "Logs" }));

      expect((await screen.findByRole("log")).textContent).toBe("ERROR: failed to build");
    });

    it("shows the log in a dialog named after the build and hides it on Escape", async () => {
      const getBuildLogs = vi.fn().mockResolvedValue({ content: "step 1" });
      await renderWithLogs(getBuildLogs);
      const user = userEvent.setup();

      await user.click(screen.getByRole("button", { name: "Logs" }));
      const dialog = await screen.findByRole("dialog", { name: "Log of build-1" });
      expect(await within(dialog).findByText(/step 1/)).toBeTruthy();
      await user.keyboard("{Escape}");

      await waitFor(() => expect(screen.queryByText(/step 1/)).toBeNull());
    });

    it("names the Application in the log dialog's title", async () => {
      const clients = createMockApiClients();
      clients.applicationAdmin.listApplications = vi
        .fn()
        .mockResolvedValue({ applications: [{ applicationId: "app-1", displayName: "storefront" }] });
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({ builds: [build({ logsRef: "s3://b/k" })] });
      clients.buildAdmin.getBuildLogs = vi.fn().mockResolvedValue({ content: "step 1" });
      renderWithProviders(<BuildList apiClients={clients} />);
      // The filter offers the name too.
      await screen.findAllByText("storefront");

      await userEvent.setup().click(screen.getByRole("button", { name: "Logs" }));

      expect(await screen.findByRole("dialog", { name: "Log of storefront build-1" })).toBeTruthy();
    });

    it("says so when the log is empty", async () => {
      await renderWithLogs(vi.fn().mockResolvedValue({ content: "" }));

      await userEvent.setup().click(screen.getByRole("button", { name: "Logs" }));

      expect(await screen.findByText("The log is empty.")).toBeTruthy();
    });

    it("shows the server's error when the log cannot be fetched", async () => {
      await renderWithLogs(vi.fn().mockRejectedValue(new Error("build log is not available")));

      await userEvent.setup().click(screen.getByRole("button", { name: "Logs" }));

      expect(await screen.findByText(/build log is not available/)).toBeTruthy();
    });
  });

  describe("following a running build's log", () => {
    async function* pieces(...contents: string[]) {
      for (const content of contents) yield { content };
    }

    it("offers Logs for a running build without an archived log and streams it", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi
        .fn()
        .mockResolvedValue({ builds: [build({ logsRef: "", status: buildStatus(2) })] });
      clients.buildAdmin.followBuildLogs = vi.fn().mockReturnValue(pieces("==> build <==\n", "step 1\n", "step 2\n"));
      clients.buildAdmin.getBuildLogs = vi.fn();
      renderWithProviders(<BuildList apiClients={clients} />);
      await screen.findByText("build-1");

      await userEvent.setup().click(screen.getByRole("button", { name: "Logs" }));

      expect(await screen.findByText(/step 2/)).toBeTruthy();
      expect(clients.buildAdmin.followBuildLogs).toHaveBeenCalledWith(
        { projectId: "project-1", environmentId: "env-1", buildId: "build-1" },
        expect.objectContaining({ signal: expect.anything() }),
      );
      expect(clients.buildAdmin.getBuildLogs).not.toHaveBeenCalled();
    });

    it("shows the stream's error when following fails", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi
        .fn()
        .mockResolvedValue({ builds: [build({ logsRef: "", status: buildStatus(2) })] });
      // biome-ignore lint/correctness/useYield: throws before yielding on purpose
      clients.buildAdmin.followBuildLogs = vi.fn().mockImplementation(async function* () {
        throw new Error("boom");
      });
      renderWithProviders(<BuildList apiClients={clients} />);
      await screen.findByText("build-1");

      await userEvent.setup().click(screen.getByRole("button", { name: "Logs" }));

      expect(await screen.findByRole("alert")).toBeTruthy();
    });

    it("does not offer Logs for a pending build", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi
        .fn()
        .mockResolvedValue({ builds: [build({ logsRef: "", status: buildStatus(1) })] });
      renderWithProviders(<BuildList apiClients={clients} />);
      await screen.findByText("build-1");

      expect(screen.queryByRole("button", { name: "Logs" })).toBeNull();
    });
  });

  describe("analyze failure", () => {
    function renderWithAi(ai: Record<string, unknown>, builds = [build({ status: buildStatus(4) })]) {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({ builds });
      (clients as unknown as { ai: unknown }).ai = ai;
      renderWithProviders(<BuildList apiClients={clients} />);
      return clients;
    }

    it("offers Analyze only for a failed build when AI is available", async () => {
      renderWithAi({ getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }) }, [
        build({ status: buildStatus(4) }),
        build({ buildId: "build-2", status: buildStatus(3) }),
      ]);
      await screen.findByText("build-2");

      expect(await screen.findAllByRole("button", { name: "Analyze cause" })).toHaveLength(1);
    });

    it("hides Analyze when no AI credential resolves", async () => {
      renderWithAi({ getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: false }) });
      await screen.findByText("build-1");

      await waitFor(() => expect(screen.queryByRole("button", { name: "Analyze cause" })).toBeNull());
    });

    it("hides Analyze when the availability lookup fails", async () => {
      renderWithAi({ getEffectiveAiCredential: vi.fn().mockRejectedValue(new Error("denied")) });
      await screen.findByText("build-1");

      expect(screen.queryByRole("button", { name: "Analyze cause" })).toBeNull();
    });

    it("runs the analysis for the build and shows the diagnosis", async () => {
      const analyzeFailure = vi.fn().mockResolvedValue(
        analysisRun({
          summary: "The build ran out of memory",
          probableCause: "Compiler OOM",
          evidence: [{ source: "build logs", excerpt: "signal: killed" }],
          suggestions: ["Raise the build memory limit"],
        }),
      );
      const clients = renderWithAi({
        getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }),
        analyzeFailure,
      });
      const user = userEvent.setup();

      await user.click(await screen.findByRole("button", { name: "Analyze cause" }));

      expect(await screen.findByText("The build ran out of memory")).toBeTruthy();
      expect(screen.getByText("Compiler OOM")).toBeTruthy();
      expect(screen.getByText("signal: killed")).toBeTruthy();
      expect(screen.getByText("Raise the build memory limit")).toBeTruthy();
      expect(analyzeFailure).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        target: { case: "buildId", value: "build-1" },
      });
      expect(clients.buildAdmin.listBuilds).toHaveBeenCalled();
    });

    it("shows the server's message when the analysis fails", async () => {
      renderWithAi({
        getEffectiveAiCredential: vi.fn().mockResolvedValue({ available: true }),
        analyzeFailure: vi.fn().mockRejectedValue(new Error("daily token limit reached")),
      });

      await userEvent.setup().click(await screen.findByRole("button", { name: "Analyze cause" }));

      expect(await screen.findByText(/daily token limit reached/)).toBeTruthy();
    });
  });

  describe("live refresh (ADR-0102)", () => {
    it("refetches the list when a notification for a build arrives", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi
        .fn()
        .mockResolvedValueOnce({ builds: [build({ status: buildStatus(2) })] }) // RUNNING
        .mockResolvedValue({ builds: [build({ status: buildStatus(3) })] }); // SUCCEEDED
      renderWithProviders(<BuildList apiClients={clients} />);
      expect(await screen.findByText("Running")).toBeTruthy();

      act(() => publishNotification({ build_id: "build-1", environment_id: "env-1" }));

      expect(await screen.findByText("Succeeded")).toBeTruthy();
    });

    it("refetches the list when the notification stream reconnects", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({ builds: [build({ status: buildStatus(3) })] });
      renderWithProviders(<BuildList apiClients={clients} />);
      await screen.findByText("Succeeded");

      act(() => publishReconnect());

      await waitFor(() => expect(clients.buildAdmin.listBuilds).toHaveBeenCalledTimes(2));
    });

    it("polls while a build is Running and stops once every build is terminal", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi
        .fn()
        .mockResolvedValueOnce({ builds: [build({ status: buildStatus(2) })] })
        .mockResolvedValue({ builds: [build({ status: buildStatus(3) })] });
      renderWithProviders(<BuildList apiClients={clients} />);

      expect(await screen.findByText("Succeeded", {}, { timeout: 3000 })).toBeTruthy();
      expect(clients.buildAdmin.listBuilds).toHaveBeenCalledTimes(2);
    });
  });

  describe("cancelling", () => {
    it("asks for confirmation before cancelling a running build and sends nothing until confirmed", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({ builds: [build({ status: buildStatus(2) })] });
      const cancelBuild = vi.fn().mockResolvedValue({});
      (clients.buildAdmin as any).cancelBuild = cancelBuild;
      renderWithProviders(<BuildList apiClients={clients} />);

      await userEvent.click(await screen.findByRole("button", { name: "Cancel" }));
      expect(cancelBuild).not.toHaveBeenCalled();
      await userEvent.click(await screen.findByRole("button", { name: "Cancel build" }));

      await waitFor(() =>
        expect(cancelBuild).toHaveBeenCalledWith({
          projectId: "project-1",
          environmentId: "env-1",
          buildId: "build-1",
        }),
      );
    });

    it("does not send the cancellation when the user keeps the build running", async () => {
      const clients = createMockApiClients();
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({ builds: [build({ status: buildStatus(1) })] });
      const cancelBuild = vi.fn();
      (clients.buildAdmin as any).cancelBuild = cancelBuild;
      renderWithProviders(<BuildList apiClients={clients} />);

      await userEvent.click(await screen.findByRole("button", { name: "Cancel" }));
      await userEvent.click(await screen.findByRole("button", { name: "Keep running" }));

      expect(cancelBuild).not.toHaveBeenCalled();
    });

    it("offers no cancel button for a finished build and labels a cancelled one Cancelled without a detail", async () => {
      const clients = createMockApiClients();
      const stopped = { phase: ResourcePhase.STOPPED, reason: "Cancelled", message: "" } as ResourceStatus;
      clients.buildAdmin.listBuilds = vi.fn().mockResolvedValue({
        builds: [
          build({ buildId: "build-ok", status: buildStatus(3) }),
          build({
            buildId: "build-cx",
            status: stopped,
            conditions: [
              { type: "Succeeded", status: "False", reason: "Cancelled", message: "the build was cancelled" },
            ],
          }),
        ],
      });
      renderWithProviders(<BuildList apiClients={clients} />);

      expect(await screen.findByText("Cancelled")).toBeTruthy();
      expect(screen.queryByRole("button", { name: "Cancel" })).toBeNull();
      expect(screen.queryByText(/the build was cancelled/)).toBeNull();
    });
  });
});
