import type { ApiClients } from "@minerva/api-client";
import { JobConcurrencyPolicy, ResourcePhase, type ResourceStatus } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { renderFeature } from "../../test/render-feature";
import { JobRoutes } from "./job-routes";

const PROJECT_ID = "project-1";
const ENV_ID = "env-1";
const JOB_ID = "11111111-1111-4111-8111-111111111111";
const NEW_JOB_ID = "22222222-2222-4222-8222-222222222222";
const JOBS_ROUTE = "/o/acme-o1/p/web-p1/e/prod-e1/jobs";
const JOB_PARAM = formatScopedParam("Nightly report", JOB_ID);

const status = (phase: ResourcePhase, reason = ""): ResourceStatus =>
  ({ phase, reason, message: "" }) as ResourceStatus;
const ts = (seconds: number) => ({ seconds: BigInt(seconds), nanos: 0 });

const job = (overrides: Record<string, unknown> = {}) => ({
  jobId: JOB_ID,
  projectId: PROJECT_ID,
  environmentId: ENV_ID,
  name: "nightly-report",
  etag: "e1",
  status: status(ResourcePhase.AVAILABLE, "Ready"),
  conditions: [],
  createTime: ts(1_700_000_000),
  settings: {
    displayName: "Nightly report",
    buildId: "build-ok",
    configRef: "",
    schedule: "0 3 * * *",
    concurrencyPolicy: JobConcurrencyPolicy.FORBID,
    startingDeadlineSeconds: 60,
    activeDeadlineSeconds: 3600,
    backoffLimit: 2,
    container: { command: ["/bin/report"], args: ["--full"], env: [{ name: "MODE", value: "batch" }] },
  },
  ...overrides,
});

const builds = [
  {
    buildId: "build-ok",
    resolvedCommit: "abc1234def",
    status: status(ResourcePhase.AVAILABLE),
    startTime: ts(1_700_000_000),
  },
  {
    buildId: "build-bad",
    resolvedCommit: "fff9999000",
    status: status(ResourcePhase.FAILED),
    startTime: ts(1_700_000_100),
  },
];

const createdJob = job({ jobId: NEW_JOB_ID, name: "cleanup", settings: { displayName: "Cleanup" } });

function createClients(jobAdmin: Record<string, unknown> = {}): ApiClients {
  return {
    jobAdmin: {
      listJobs: vi.fn().mockResolvedValue({ jobs: [job()], nextPageToken: "" }),
      // The detail page of the job just created must see that job, or it redirects to another URL.
      getJob: vi.fn(async ({ jobId }: { jobId: string }) => (jobId === NEW_JOB_ID ? createdJob : job())),
      listJobRuns: vi.fn().mockResolvedValue({ runs: [] }),
      createJob: vi.fn().mockResolvedValue(createdJob),
      updateJob: vi.fn().mockResolvedValue(job()),
      deleteJob: vi.fn().mockResolvedValue({}),
      ...jobAdmin,
    },
    buildAdmin: { listBuilds: vi.fn().mockResolvedValue({ builds }) },
    volumeAdmin: { listVolumes: vi.fn().mockResolvedValue({ volumes: [] }) },
    configAdmin: { listConfigRevisions: vi.fn().mockResolvedValue({ configRevisions: [] }) },
  } as unknown as ApiClients;
}

function renderJobs(clients: ApiClients, route = JOBS_ROUTE) {
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
      <Routes>
        <Route path="/o/:org/p/:project/e/:env/jobs/*" element={<JobRoutes apiClients={clients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
}

// A test that ends with a Radix Select or Dialog open leaves its body lock behind, which unmount cleanup does not always undo.
beforeEach(() => {
  document.body.style.pointerEvents = "";
});

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "Create job" }));
  return await screen.findByRole("dialog");
}

describe("Job creation", () => {
  it("creates a job from the dialog and opens its detail page", async () => {
    const clients = createClients();
    const user = userEvent.setup();
    renderJobs(clients);

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Name"), "cleanup");
    await user.type(within(dialog).getByLabelText("Display name"), "Cleanup");
    await user.click(within(dialog).getByRole("combobox", { name: "Build" }));
    await user.click(await screen.findByRole("option", { name: /abc1234/ }));
    await user.type(within(dialog).getByLabelText("Schedule (UTC)"), "0 3 * * *");
    await user.type(within(dialog).getByLabelText("Command"), "/bin/cleanup{Enter}--force");
    await user.type(within(dialog).getByLabelText("Environment variables"), "MODE=batch");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() => expect(clients.jobAdmin.createJob).toHaveBeenCalledTimes(1));
    expect(clients.jobAdmin.createJob).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
      name: "cleanup",
      settings: {
        displayName: "Cleanup",
        buildId: "build-ok",
        configRef: "",
        schedule: "0 3 * * *",
        concurrencyPolicy: JobConcurrencyPolicy.FORBID,
        startingDeadlineSeconds: 0,
        activeDeadlineSeconds: 0,
        backoffLimit: 0,
        volumes: [],
        container: { command: ["/bin/cleanup", "--force"], args: [], env: [{ name: "MODE", value: "batch" }] },
      },
    });
    await waitFor(() =>
      expect(screen.getByTestId("location").textContent).toBe(
        `${JOBS_ROUTE}/${formatScopedParam("Cleanup", NEW_JOB_ID)}`,
      ),
    );
  });

  it("offers only succeeded builds", async () => {
    const user = userEvent.setup();
    renderJobs(createClients());

    const dialog = await openCreateDialog(user);
    await user.click(within(dialog).getByRole("combobox", { name: "Build" }));

    expect(await screen.findByRole("option", { name: /abc1234/ })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /fff9999/ })).toBeNull();
  });

  it("keeps the create button disabled until name, display name and build are set", async () => {
    const user = userEvent.setup();
    renderJobs(createClients());

    const dialog = await openCreateDialog(user);

    expect((within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows the server's error and stays open when creation fails", async () => {
    const createJob = vi.fn().mockRejectedValue(new Error("Build has not succeeded"));
    const user = userEvent.setup();
    renderJobs(createClients({ createJob }));

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Name"), "cleanup");
    await user.type(within(dialog).getByLabelText("Display name"), "Cleanup");
    await user.click(within(dialog).getByRole("combobox", { name: "Build" }));
    await user.click(await screen.findByRole("option", { name: /abc1234/ }));
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/Build has not succeeded/)).toBeTruthy();
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("rejects a malformed environment variable without calling the server", async () => {
    const clients = createClients();
    const user = userEvent.setup();
    renderJobs(clients);

    const dialog = await openCreateDialog(user);
    await user.type(within(dialog).getByLabelText("Name"), "cleanup");
    await user.type(within(dialog).getByLabelText("Display name"), "Cleanup");
    await user.click(within(dialog).getByRole("combobox", { name: "Build" }));
    await user.click(await screen.findByRole("option", { name: /abc1234/ }));
    await user.type(within(dialog).getByLabelText("Environment variables"), "NOEQ");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    expect(await within(dialog).findByText(/line 1/)).toBeTruthy();
    expect(clients.jobAdmin.createJob).not.toHaveBeenCalled();
  });
});

describe("Job settings", () => {
  it("saves changed settings with the etag it read and a settings.* update mask", async () => {
    const clients = createClients();
    const user = userEvent.setup();
    renderJobs(clients, `${JOBS_ROUTE}/${JOB_PARAM}/settings`);

    const schedule = await screen.findByLabelText("Schedule (UTC)");
    expect((schedule as HTMLInputElement).value).toBe("0 3 * * *");
    await user.clear(schedule);
    await user.type(schedule, "0 4 * * *");
    await user.click(screen.getByRole("button", { name: "Save settings" }));

    await waitFor(() => expect(clients.jobAdmin.updateJob).toHaveBeenCalledTimes(1));
    expect(clients.jobAdmin.updateJob).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
      jobId: JOB_ID,
      resource: {
        etag: "e1",
        settings: {
          displayName: "Nightly report",
          buildId: "build-ok",
          configRef: "",
          schedule: "0 4 * * *",
          concurrencyPolicy: JobConcurrencyPolicy.FORBID,
          startingDeadlineSeconds: 60,
          activeDeadlineSeconds: 3600,
          backoffLimit: 2,
          volumes: [],
          container: { command: ["/bin/report"], args: ["--full"], env: [{ name: "MODE", value: "batch" }] },
        },
      },
      updateMask: {
        paths: [
          "settings.displayName",
          "settings.buildId",
          "settings.container",
          "settings.configRef",
          "settings.schedule",
          "settings.concurrencyPolicy",
          "settings.startingDeadlineSeconds",
          "settings.activeDeadlineSeconds",
          "settings.backoffLimit",
          "settings.volumes",
        ],
      },
    });
  });

  it("reports a failed save", async () => {
    const updateJob = vi.fn().mockRejectedValue(new Error("etag mismatch"));
    const user = userEvent.setup();
    renderJobs(createClients({ updateJob }), `${JOBS_ROUTE}/${JOB_PARAM}/settings`);

    await user.click(await screen.findByRole("button", { name: "Save settings" }));

    expect(await screen.findByText(/etag mismatch/)).toBeTruthy();
  });

  it("deletes the job after the name is typed and returns to the list", async () => {
    const clients = createClients();
    const user = userEvent.setup();
    renderJobs(clients, `${JOBS_ROUTE}/${JOB_PARAM}/settings`);

    await user.click(await screen.findByRole("button", { name: "Delete job" }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete permanently" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("Type Nightly report to confirm"), "Nightly report");
    await user.click(confirm);

    await waitFor(() =>
      expect(clients.jobAdmin.deleteJob).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        environmentId: ENV_ID,
        jobId: JOB_ID,
      }),
    );
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(JOBS_ROUTE));
  });
});
