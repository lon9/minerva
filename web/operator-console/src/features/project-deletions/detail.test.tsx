import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ProjectDeletionEdgeKind,
  ProjectDeletionEdgeSchema,
  ProjectDeletionTaskSchema,
  ProjectDeletionTaskState,
  ProjectState,
  ResourceStatusSchema,
} from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature } from "../../test/render-feature";
import ProjectDeletionDetailFeature from "./detail";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

// @xyflow/react measures via ResizeObserver, which jsdom lacks.
class ResizeObserverStub {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}
(globalThis as any).ResizeObserver = ResizeObserverStub;

const FIXED_NOW = new Date("2026-09-29T00:00:00Z");

function detail(overrides: Record<string, unknown> = {}) {
  return {
    state: ProjectState.DELETING,
    deleteRequestTime: timestampFromDate(new Date("2026-08-30T00:00:00Z")),
    gracePeriodExpireTime: timestampFromDate(new Date("2026-09-29T00:00:00Z")),
    tasks: [
      create(ProjectDeletionTaskSchema, {
        serviceName: "application",
        stage: 0,
        state: ProjectDeletionTaskState.FAILED,
        attempts: 5,
        lastError: "registry unreachable",
        updateTime: timestampFromDate(new Date("2026-09-28T12:00:00Z")),
      }),
      create(ProjectDeletionTaskSchema, { serviceName: "iam", stage: 1, state: ProjectDeletionTaskState.PENDING }),
      create(ProjectDeletionTaskSchema, {
        serviceName: "storage",
        stage: 1,
        state: ProjectDeletionTaskState.SKIPPED,
        skippedBy: "operator-1",
        skipReason: "bucket purged by hand",
      }),
    ],
    edges: [
      create(ProjectDeletionEdgeSchema, {
        fromService: "application",
        toService: "iam",
        kind: ProjectDeletionEdgeKind.HARD,
      }),
    ],
    ...overrides,
  };
}

interface Clients {
  getProjectDeletion: ReturnType<typeof vi.fn>;
  retryProjectDeletionTask?: ReturnType<typeof vi.fn>;
  skipProjectDeletionTask?: ReturnType<typeof vi.fn>;
}

function renderDetail(clients: Clients, state?: unknown) {
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    projectPlatformAdmin: {
      retryProjectDeletionTask: vi.fn().mockResolvedValue({}),
      skipProjectDeletionTask: vi.fn().mockResolvedValue({}),
      ...clients,
    },
  } as any);
  return renderFeature(
    <Routes>
      <Route path="/project-deletions/:projectId" element={<ProjectDeletionDetailFeature now={() => FIXED_NOW} />} />
    </Routes>,
    { route: "/project-deletions/p-1", state },
  );
}

describe("ProjectDeletionDetailFeature", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReset();
    vi.mocked(buildOperatorApiClients).mockReset();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("requests the deletion for the project in the URL and draws each task with its stage and state", async () => {
    const get = vi.fn().mockResolvedValue(detail());
    renderDetail({ getProjectDeletion: get });

    const application = await screen.findByTestId("dag-node-application");

    expect(get).toHaveBeenCalledWith({ projectId: "p-1" });
    expect(within(application).getByText("Stage 1 · Failed")).toBeTruthy();
    expect(within(screen.getByTestId("dag-node-iam")).getByText("Stage 2 · Pending")).toBeTruthy();
    expect(screen.getByText("Deleting")).toBeTruthy();
  });

  it("flags a Project that awaits an operator and leaves a progressing one unflagged", async () => {
    const status = create(ResourceStatusSchema, {
      reason: "AwaitingOperator",
      message: "1 cleanup task(s) failed; an operator has to retry or skip them",
    });
    const { unmount } = renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail({ status })) });
    const badge = await screen.findByText("Awaiting operator");
    expect(badge.getAttribute("title")).toBe(status.message);
    unmount();

    renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail()) });
    await screen.findByText("Deleting");
    expect(screen.queryByText("Awaiting operator")).toBeNull();
  });

  it("titles the page with the Project name when the list link carried it, and with the id otherwise", async () => {
    const get = vi.fn().mockResolvedValue(detail());
    const { unmount } = renderDetail({ getProjectDeletion: get }, { projectName: "billing-api" });
    expect(await screen.findByRole("heading", { level: 1, name: "Project deletion billing-api" })).toBeTruthy();
    expect(screen.getByText(/Project ID: p-1\./)).toBeTruthy();
    unmount();

    renderDetail({ getProjectDeletion: get });
    expect(await screen.findByRole("heading", { level: 1, name: "Project deletion p-1" })).toBeTruthy();
  });

  it("shows attempts and the last error of a selected task", async () => {
    renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail()) });

    await userEvent.click(await screen.findByTestId("dag-node-application"));

    const panel = screen.getByRole("region", { name: "Task details" });
    expect(within(panel).getByText("registry unreachable")).toBeTruthy();
    expect(within(panel).getByText("5")).toBeTruthy();
  });

  it("shows who skipped a SKIPPED task and why, and nothing of the kind for other tasks", async () => {
    renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail()) });

    await userEvent.click(await screen.findByTestId("dag-node-storage"));
    const panel = screen.getByRole("region", { name: "Task details" });
    expect(within(panel).getByText("operator-1")).toBeTruthy();
    expect(within(panel).getByText("bucket purged by hand")).toBeTruthy();

    await userEvent.click(screen.getByTestId("dag-node-iam"));
    expect(within(screen.getByRole("region", { name: "Task details" })).queryByText("Skipped by")).toBeNull();
  });

  it("offers Retry and Skip only for a FAILED task", async () => {
    renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail()) });

    await userEvent.click(await screen.findByTestId("dag-node-iam"));
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Skip" })).toBeNull();

    await userEvent.click(screen.getByTestId("dag-node-application"));
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Skip" })).toBeTruthy();
  });

  it("retries the selected task and refetches the deletion", async () => {
    const get = vi.fn().mockResolvedValue(detail());
    const retry = vi.fn().mockResolvedValue({});
    renderDetail({ getProjectDeletion: get, retryProjectDeletionTask: retry });
    await userEvent.click(await screen.findByTestId("dag-node-application"));

    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    await waitFor(() => expect(retry).toHaveBeenCalledWith({ projectId: "p-1", serviceName: "application" }));
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("Retry requested for application")).toBeTruthy();
  });

  it("requires a reason before Skip can be confirmed, then skips with it", async () => {
    const get = vi.fn().mockResolvedValue(detail());
    const skip = vi.fn().mockResolvedValue({});
    renderDetail({ getProjectDeletion: get, skipProjectDeletionTask: skip });
    await userEvent.click(await screen.findByTestId("dag-node-application"));
    await userEvent.click(screen.getByRole("button", { name: "Skip" }));

    const confirm = await screen.findByRole("button", { name: "Confirm skip" });
    expect((confirm as HTMLButtonElement).disabled).toBe(true);

    await userEvent.type(screen.getByLabelText("Reason"), "  service decommissioned  ");
    expect((confirm as HTMLButtonElement).disabled).toBe(false);
    await userEvent.click(confirm);

    await waitFor(() =>
      expect(skip).toHaveBeenCalledWith({
        projectId: "p-1",
        serviceName: "application",
        reason: "service decommissioned",
      }),
    );
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("Skipped application")).toBeTruthy();
  });

  it("does not skip when the reason is only whitespace", async () => {
    const skip = vi.fn();
    renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail()), skipProjectDeletionTask: skip });
    await userEvent.click(await screen.findByTestId("dag-node-application"));
    await userEvent.click(screen.getByRole("button", { name: "Skip" }));

    await userEvent.type(await screen.findByLabelText("Reason"), "   ");

    expect((screen.getByRole("button", { name: "Confirm skip" }) as HTMLButtonElement).disabled).toBe(true);
    expect(skip).not.toHaveBeenCalled();
  });

  it("closes the skip dialog if the task stops being FAILED while it is open", async () => {
    const failed = detail();
    const retried = detail({
      tasks: [
        create(ProjectDeletionTaskSchema, {
          serviceName: "application",
          stage: 0,
          state: ProjectDeletionTaskState.PENDING,
        }),
        create(ProjectDeletionTaskSchema, { serviceName: "iam", stage: 1, state: ProjectDeletionTaskState.PENDING }),
      ],
    });
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const get = vi.fn().mockResolvedValueOnce(failed).mockResolvedValue(retried);
    renderDetail({ getProjectDeletion: get });
    await userEvent.click(await screen.findByTestId("dag-node-application"));
    await userEvent.click(screen.getByRole("button", { name: "Skip" }));
    await screen.findByRole("button", { name: "Confirm skip" });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(5100);
    });

    await waitFor(() => expect(screen.queryByRole("button", { name: "Confirm skip" })).toBeNull());
  });

  it("shows a failed skip inside the dialog", async () => {
    renderDetail({
      getProjectDeletion: vi.fn().mockResolvedValue(detail()),
      skipProjectDeletionTask: vi.fn().mockRejectedValue(new Error("task is no longer FAILED")),
    });
    await userEvent.click(await screen.findByTestId("dag-node-application"));
    await userEvent.click(screen.getByRole("button", { name: "Skip" }));
    await userEvent.type(await screen.findByLabelText("Reason"), "gone");

    await userEvent.click(screen.getByRole("button", { name: "Confirm skip" }));

    expect(await within(screen.getByRole("dialog")).findByText(/task is no longer FAILED/)).toBeTruthy();
  });

  it("starts each skip with an empty reason", async () => {
    renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail()) });
    await userEvent.click(await screen.findByTestId("dag-node-application"));
    await userEvent.click(screen.getByRole("button", { name: "Skip" }));
    await userEvent.type(await screen.findByLabelText("Reason"), "first");
    await userEvent.keyboard("{Escape}");

    await userEvent.click(screen.getByRole("button", { name: "Skip" }));

    expect(((await screen.findByLabelText("Reason")) as HTMLTextAreaElement).value).toBe("");
  });

  it("shows the error when Retry fails", async () => {
    renderDetail({
      getProjectDeletion: vi.fn().mockResolvedValue(detail()),
      retryProjectDeletionTask: vi.fn().mockRejectedValue(new Error("task is no longer FAILED")),
    });
    await userEvent.click(await screen.findByTestId("dag-node-application"));

    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText(/task is no longer FAILED/)).toBeTruthy();
  });

  it("polls every 5 seconds while the Project is DELETING", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const get = vi.fn().mockResolvedValue(detail());
    renderDetail({ getProjectDeletion: get });
    await screen.findByTestId("dag-node-application");
    const callsBefore = get.mock.calls.length;

    await act(async () => {
      await vi.advanceTimersByTimeAsync(5100);
    });

    expect(get.mock.calls.length).toBeGreaterThan(callsBefore);
  });

  it("stops polling once the Project is no longer DELETING", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const get = vi.fn().mockResolvedValue(detail({ state: ProjectState.DELETED }));
    renderDetail({ getProjectDeletion: get });
    await screen.findByTestId("dag-node-application");
    const callsBefore = get.mock.calls.length;

    await act(async () => {
      await vi.advanceTimersByTimeAsync(15_000);
    });

    expect(get.mock.calls.length).toBe(callsBefore);
  });

  it("shows a retryable load error, e.g. for a Project that is not being deleted", async () => {
    const get = vi.fn().mockRejectedValueOnce(new Error("project not found")).mockResolvedValue(detail());
    renderDetail({ getProjectDeletion: get });

    expect(await screen.findByText("Could not load the project deletion")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByTestId("dag-node-application")).toBeTruthy();
  });

  it("links back to the Project Deletions list", async () => {
    renderDetail({ getProjectDeletion: vi.fn().mockResolvedValue(detail()) });

    const link = await screen.findByRole("link", { name: /Project Deletions/ });

    expect(link.getAttribute("href")).toBe("/project-deletions");
  });

  it("says when the grace period has expired", async () => {
    renderDetail({
      getProjectDeletion: vi.fn().mockResolvedValue(
        detail({
          state: ProjectState.DELETE_REQUESTED,
          tasks: [],
          edges: [],
          gracePeriodExpireTime: timestampFromDate(FIXED_NOW),
        }),
      ),
    });

    expect(await screen.findByText("Grace period left: Expired")).toBeTruthy();
  });

  it("shows the grace period left while DELETE_REQUESTED", async () => {
    renderDetail({
      getProjectDeletion: vi.fn().mockResolvedValue(
        detail({
          state: ProjectState.DELETE_REQUESTED,
          tasks: [],
          edges: [],
          gracePeriodExpireTime: timestampFromDate(new Date("2026-10-02T05:00:00Z")),
        }),
      ),
    });

    expect(await screen.findByText("Grace period left: 3d 5h")).toBeTruthy();
    expect(screen.getByText("No cascade tasks yet")).toBeTruthy();
  });
});
