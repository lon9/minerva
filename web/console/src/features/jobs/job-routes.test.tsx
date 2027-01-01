import type { ApiClients } from "@minerva/api-client";
import {
  JobConcurrencyPolicy,
  JobRunTrigger,
  ResourcePhase,
  type ResourceStatus,
  WorkloadKind,
} from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { renderFeature } from "../../test/render-feature";
import { JobRoutes } from "./job-routes";

const PROJECT_ID = "project-1";
const ENV_ID = "env-1";
const JOB_ID = "11111111-1111-4111-8111-111111111111";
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
    buildId: "build-1",
    schedule: "0 3 * * *",
    concurrencyPolicy: JobConcurrencyPolicy.FORBID,
    startingDeadlineSeconds: 60,
    activeDeadlineSeconds: 3600,
    backoffLimit: 2,
    container: { command: ["/bin/report"], args: ["--full"], env: [{ name: "MODE", value: "batch" }] },
  },
  ...overrides,
});

const run = (overrides: Record<string, unknown> = {}) => ({
  runName: "nightly-report-run-1",
  jobId: JOB_ID,
  trigger: JobRunTrigger.MANUAL,
  status: status(ResourcePhase.AVAILABLE, "Succeeded"),
  startTime: ts(1_700_000_000),
  completionTime: ts(1_700_000_042),
  failedPods: 0,
  ...overrides,
});

function createClients(jobAdmin: Record<string, unknown> = {}): ApiClients {
  return {
    workloadObs: {
      getWorkloadLogs: vi.fn().mockImplementation(() => ({ async *[Symbol.asyncIterator]() {} })),
    },
    jobAdmin: {
      listJobs: vi.fn().mockResolvedValue({ jobs: [job()], nextPageToken: "" }),
      getJob: vi.fn().mockResolvedValue(job()),
      listJobRuns: vi.fn().mockResolvedValue({ runs: [run()] }),
      runJob: vi.fn().mockResolvedValue({ runName: "nightly-report-run-2" }),
      ...jobAdmin,
    },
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

describe("JobList", () => {
  it("lists the environment's jobs with status and schedule, linking to each detail page", async () => {
    const clients = createClients();

    renderJobs(clients);

    const link = await screen.findByRole("link", { name: "Nightly report" });
    expect(link.getAttribute("href")).toBe(`${JOBS_ROUTE}/${JOB_PARAM}`);
    const table = within(screen.getByRole("table"));
    expect(table.getByText("Ready")).toBeTruthy();
    expect(table.getByText("0 3 * * *")).toBeTruthy();
    expect(clients.jobAdmin.listJobs).toHaveBeenCalledWith({ projectId: PROJECT_ID, environmentId: ENV_ID });
  });

  it("shows manual-only for a job without a schedule", async () => {
    const clients = createClients({
      listJobs: vi.fn().mockResolvedValue({ jobs: [job({ settings: { displayName: "Migrate", schedule: "" } })] }),
    });

    renderJobs(clients);

    expect(await screen.findByText("Manual only")).toBeTruthy();
  });

  it("shows an empty state when there are no jobs", async () => {
    renderJobs(createClients({ listJobs: vi.fn().mockResolvedValue({ jobs: [], nextPageToken: "" }) }));

    expect(await screen.findByText("No jobs yet")).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const listJobs = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ jobs: [job()] });
    const user = userEvent.setup();
    renderJobs(createClients({ listJobs }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("link", { name: "Nightly report" })).toBeTruthy();
  });
});

describe("JobDetail", () => {
  it("loads the job named by the URL and shows its settings on the overview", async () => {
    const clients = createClients();

    renderJobs(clients, `${JOBS_ROUTE}/${JOB_PARAM}`);

    expect(await screen.findByRole("heading", { name: "Nightly report", level: 1 })).toBeTruthy();
    expect(clients.jobAdmin.getJob).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
      jobId: JOB_ID,
    });
    expect(screen.getByText("build-1")).toBeTruthy();
    expect(screen.getByText("/bin/report")).toBeTruthy();
    expect(screen.getByText("MODE=batch")).toBeTruthy();
    expect(screen.getByText("Skip while a run is active")).toBeTruthy();
  });

  it("rewrites a stale name to the canonical URL, keeping the tab", async () => {
    renderJobs(createClients(), `${JOBS_ROUTE}/old-name-${JOB_ID}/runs`);

    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${JOBS_ROUTE}/${JOB_PARAM}/runs`));
  });

  it("starts a run when Run now is pressed", async () => {
    const clients = createClients();
    const user = userEvent.setup();
    renderJobs(clients, `${JOBS_ROUTE}/${JOB_PARAM}`);

    await user.click(await screen.findByRole("button", { name: "Run now" }));

    await waitFor(() =>
      expect(clients.jobAdmin.runJob).toHaveBeenCalledWith({
        projectId: PROJECT_ID,
        environmentId: ENV_ID,
        jobId: JOB_ID,
      }),
    );
    expect(await screen.findByText("Run nightly-report-run-2 requested")).toBeTruthy();
  });

  it("shows a not-found page when the job does not exist", async () => {
    const { Code, ConnectError } = await import("@connectrpc/connect");
    const getJob = vi.fn().mockRejectedValue(new ConnectError("gone", Code.NotFound));
    renderJobs(createClients({ getJob }), `${JOBS_ROUTE}/${JOB_PARAM}`);

    expect(await screen.findByText("Page not found")).toBeTruthy();
  });
});

describe("JobRunsTab", () => {
  it("lists the recent runs with outcome, trigger and duration", async () => {
    const clients = createClients({
      listJobRuns: vi.fn().mockResolvedValue({
        runs: [
          run(),
          run({
            runName: "nightly-report-27",
            trigger: JobRunTrigger.SCHEDULE,
            status: status(ResourcePhase.FAILED, "BackoffLimitExceeded"),
            completionTime: ts(1_700_000_105),
            failedPods: 3,
          }),
        ],
      }),
    });

    renderJobs(clients, `${JOBS_ROUTE}/${JOB_PARAM}/runs`);

    expect(await screen.findByText("nightly-report-run-1")).toBeTruthy();
    expect(screen.getByText("Succeeded")).toBeTruthy();
    expect(screen.getByText("Failed")).toBeTruthy();
    expect(screen.getByText("Manual")).toBeTruthy();
    expect(screen.getByText("Schedule")).toBeTruthy();
    expect(screen.getByText("42s")).toBeTruthy();
    expect(screen.getByText("1m 45s")).toBeTruthy();
    expect(clients.jobAdmin.listJobRuns).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
      jobId: JOB_ID,
    });
  });

  it("shows an empty state and the retention note when nothing has run", async () => {
    renderJobs(
      createClients({ listJobRuns: vi.fn().mockResolvedValue({ runs: [] }) }),
      `${JOBS_ROUTE}/${JOB_PARAM}/runs`,
    );

    expect(await screen.findByText("No runs yet")).toBeTruthy();
    expect(screen.getByText(/Recent runs only/)).toBeTruthy();
  });
});

describe("JobLogsTab", () => {
  it("reads the logs of this Job", async () => {
    const clients = createClients();

    renderJobs(clients, `${JOBS_ROUTE}/${JOB_PARAM}/logs`);

    await waitFor(() => expect(clients.workloadObs.getWorkloadLogs).toHaveBeenCalled());
    expect(vi.mocked(clients.workloadObs.getWorkloadLogs).mock.calls[0]?.[0]).toMatchObject({
      workloadKind: WorkloadKind.JOB,
      workloadId: JOB_ID,
    });
    expect(screen.getByRole("link", { name: "Logs" })).toBeTruthy();
  });
});
