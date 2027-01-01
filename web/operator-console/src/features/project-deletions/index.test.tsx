import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ProjectDeletionSummarySchema,
  ProjectDeletionTaskCountsSchema,
  ProjectState,
  ResourceStatusSchema,
} from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature as renderInShell } from "../../test/render-feature";
import ProjectDeletionsFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

const FIXED_NOW = new Date("2026-09-29T00:00:00Z");

function summary(overrides: Record<string, unknown>) {
  return create(ProjectDeletionSummarySchema, {
    projectId: "p-1",
    name: "alpha",
    state: ProjectState.DELETING,
    taskCounts: create(ProjectDeletionTaskCountsSchema, { done: 2, pending: 1 }),
    ...overrides,
  });
}

function renderFeature(listProjectDeletions: ReturnType<typeof vi.fn>, route = "/") {
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    projectPlatformAdmin: { listProjectDeletions },
  } as any);
  return renderInShell(<ProjectDeletionsFeature now={() => FIXED_NOW} />, { route });
}

describe("ProjectDeletionsFeature", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReset();
    vi.mocked(buildOperatorApiClients).mockReset();
  });

  it("lists deleting projects with their state and task progress", async () => {
    renderFeature(
      vi.fn().mockResolvedValue({
        deletions: [summary({})],
        nextPageToken: "",
      }),
    );

    const row = (await screen.findByText("alpha")).closest("tr")!;
    expect(within(row).getByText("Deleting")).toBeTruthy();
    expect(within(row).getByText("2 / 3 done")).toBeTruthy();
  });

  it("flags a stalled Project as awaiting an operator, with the server's message", async () => {
    renderFeature(
      vi.fn().mockResolvedValue({
        deletions: [
          summary({
            projectId: "p-9",
            name: "stalled",
            status: create(ResourceStatusSchema, {
              reason: "AwaitingOperator",
              message: "the cleanup has not finished; an operator has been alerted",
            }),
          }),
          summary({ projectId: "p-3", name: "healthy" }),
        ],
        nextPageToken: "",
      }),
    );

    const stalled = (await screen.findByText("stalled")).closest("tr")!;
    const healthy = screen.getByText("healthy").closest("tr")!;
    expect(within(stalled).getByText("Awaiting operator")).toBeTruthy();
    expect(within(stalled).getByText("Awaiting operator").getAttribute("title")).toBe(
      "the cleanup has not finished; an operator has been alerted",
    );
    expect(within(healthy).queryByText("Awaiting operator")).toBeNull();
  });

  it("links each project to its detail page", async () => {
    renderFeature(vi.fn().mockResolvedValue({ deletions: [summary({ projectId: "p-42" })], nextPageToken: "" }));

    const link = await screen.findByRole("link", { name: "alpha" });

    expect(link.getAttribute("href")).toBe("/project-deletions/p-42");
  });

  it("counts skipped tasks as done and flags projects with a FAILED task", async () => {
    renderFeature(
      vi.fn().mockResolvedValue({
        deletions: [
          summary({
            projectId: "p-2",
            name: "broken",
            taskCounts: create(ProjectDeletionTaskCountsSchema, { done: 1, skipped: 1, failed: 1 }),
          }),
          summary({ projectId: "p-3", name: "healthy" }),
        ],
        nextPageToken: "",
      }),
    );

    const broken = (await screen.findByText("broken")).closest("tr")!;
    const healthy = screen.getByText("healthy").closest("tr")!;

    expect(within(broken).getByText("2 / 3 done")).toBeTruthy();
    expect(within(broken).getByText("1 failed")).toBeTruthy();
    expect(within(healthy).queryByText(/failed/)).toBeNull();
  });

  it("shows the remaining grace period for DELETE_REQUESTED projects", async () => {
    renderFeature(
      vi.fn().mockResolvedValue({
        deletions: [
          summary({
            state: ProjectState.DELETE_REQUESTED,
            taskCounts: undefined,
            gracePeriodExpireTime: timestampFromDate(new Date("2026-10-02T05:00:00Z")),
          }),
        ],
        nextPageToken: "",
      }),
    );

    const row = (await screen.findByText("alpha")).closest("tr")!;

    expect(within(row).getByText("3d 5h")).toBeTruthy();
  });

  it("requests only the chosen state and keeps it in the URL", async () => {
    const list = vi.fn().mockResolvedValue({ deletions: [], nextPageToken: "" });
    renderFeature(list);
    await waitFor(() => expect(list).toHaveBeenCalledTimes(1));
    expect(list.mock.calls[0][0]).toMatchObject({ stateFilter: [] });

    await userEvent.click(screen.getByRole("combobox", { name: "State" }));
    await userEvent.click(await screen.findByRole("option", { name: "Deleting" }));

    await waitFor(() =>
      expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ stateFilter: [ProjectState.DELETING] })),
    );
    expect(screen.getByTestId("location").textContent).toBe("/?state=DELETING");
  });

  it("opens with the state filter from a shared link", async () => {
    const list = vi.fn().mockResolvedValue({ deletions: [], nextPageToken: "" });
    renderFeature(list, "/?state=DELETE_REQUESTED");

    await waitFor(() =>
      expect(list).toHaveBeenCalledWith(expect.objectContaining({ stateFilter: [ProjectState.DELETE_REQUESTED] })),
    );
  });

  it("ignores an unknown state in the URL", async () => {
    const list = vi.fn().mockResolvedValue({ deletions: [], nextPageToken: "" });
    renderFeature(list, "/?state=BOGUS");

    await waitFor(() => expect(list).toHaveBeenCalledWith(expect.objectContaining({ stateFilter: [] })));
  });

  it("pages forward with the returned token and back again", async () => {
    const list = vi.fn(async ({ pageToken }: { pageToken: string }) =>
      pageToken === "tok-2"
        ? { deletions: [summary({ projectId: "p-9", name: "second" })], nextPageToken: "" }
        : { deletions: [summary({ name: "first" })], nextPageToken: "tok-2" },
    );
    renderFeature(list);
    await screen.findByText("first");

    await userEvent.click(screen.getByRole("button", { name: "Next page" }));

    expect(await screen.findByText("second")).toBeTruthy();
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ pageToken: "tok-2" }));
    expect((screen.getByRole("button", { name: "Next page" }) as HTMLButtonElement).disabled).toBe(true);

    await userEvent.click(screen.getByRole("button", { name: "Previous page" }));

    expect(await screen.findByText("first")).toBeTruthy();
  });

  it("keeps the current page on screen while the next one loads", async () => {
    const list = vi
      .fn()
      .mockResolvedValueOnce({ deletions: [summary({ name: "first" })], nextPageToken: "tok-2" })
      .mockReturnValueOnce(new Promise(() => {}));
    renderFeature(list);
    await screen.findByText("first");

    await userEvent.click(screen.getByRole("button", { name: "Next page" }));

    await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
    expect(screen.getByText("first")).toBeTruthy();
  });

  it("shows an empty message when nothing is being deleted", async () => {
    renderFeature(vi.fn().mockResolvedValue({ deletions: [], nextPageToken: "" }));

    expect(await screen.findByText("No projects are pending deletion")).toBeTruthy();
  });

  it("shows a retryable error when the list call fails", async () => {
    const list = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ deletions: [summary({})], nextPageToken: "" });
    renderFeature(list);

    expect(await screen.findByText("Could not load project deletions")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("alpha")).toBeTruthy();
  });

  it("filters the loaded rows through the URL", async () => {
    renderFeature(
      vi.fn().mockResolvedValue({
        deletions: [summary({ name: "alpha" }), summary({ projectId: "p-2", name: "beta" })],
        nextPageToken: "",
      }),
    );
    await screen.findByText("alpha");

    await userEvent.type(screen.getByRole("searchbox", { name: "Filter project deletions" }), "beta");

    expect(screen.queryByText("alpha")).toBeNull();
    expect(screen.getByText("beta")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/?q=beta");
  });
});
