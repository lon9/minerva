import { DatabasePlan, ResourcePhase } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature as renderInShell } from "../../test/render-feature";
import DatabasesFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

const summary = (overrides: Record<string, unknown> = {}) => ({
  databaseId: "db-1",
  projectId: "p-1",
  environmentId: "e-1",
  clusterId: "west",
  displayName: "main",
  version: "17",
  plan: DatabasePlan.SMALL,
  storageGb: 20,
  highAvailability: false,
  suspended: false,
  phase: ResourcePhase.AVAILABLE,
  ...overrides,
});

function renderFeature(databasePlatform: Record<string, unknown> = {}, route = "/") {
  const api = {
    listDatabasesAcrossProjects: vi.fn().mockResolvedValue({ databases: [summary()], nextPageToken: "" }),
    forceStopDatabase: vi.fn().mockResolvedValue({}),
    ...databasePlatform,
  };
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({ databasePlatform: api } as any);
  renderInShell(<DatabasesFeature />, { route });
  return api;
}

describe("Operator DatabasesFeature", () => {
  it("lists databases across projects with cluster, owner, size and phase", async () => {
    renderFeature();

    expect(await screen.findByText("main")).toBeTruthy();
    const row = screen.getByText("main").closest("tr") as HTMLElement;
    expect(within(row).getByText("west")).toBeTruthy();
    expect(within(row).getByText("p-1")).toBeTruthy();
    expect(within(row).getByText("e-1")).toBeTruthy();
    expect(within(row).getByText("Small")).toBeTruthy();
    expect(within(row).getByText("20 GB")).toBeTruthy();
    expect(within(row).getByText("Ready")).toBeTruthy();
  });

  it("narrows the list to one project", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    await screen.findByText("main");

    await user.type(screen.getByLabelText(/project id/i), "p-1");
    await user.click(screen.getByRole("button", { name: /search/i }));

    await waitFor(() =>
      expect(api.listDatabasesAcrossProjects).toHaveBeenLastCalledWith(expect.objectContaining({ projectId: "p-1" })),
    );
    expect(screen.getByTestId("location").textContent).toBe("/?projectId=p-1");
  });

  it("opens a shared link already narrowed to its project", async () => {
    const api = renderFeature({}, "/?projectId=p-9");

    await waitFor(() =>
      expect(api.listDatabasesAcrossProjects).toHaveBeenCalledWith(expect.objectContaining({ projectId: "p-9" })),
    );
    expect((screen.getByLabelText(/project id/i) as HTMLInputElement).value).toBe("p-9");
  });

  it("loads the next page on request", async () => {
    const user = userEvent.setup();
    const api = renderFeature({
      listDatabasesAcrossProjects: vi
        .fn()
        .mockResolvedValueOnce({ databases: [summary()], nextPageToken: "t2" })
        .mockResolvedValueOnce({
          databases: [summary({ databaseId: "db-2", displayName: "second" })],
          nextPageToken: "",
        }),
    });
    await screen.findByText("main");

    await user.click(screen.getByRole("button", { name: /load more/i }));

    expect(await screen.findByText("second")).toBeTruthy();
    expect(api.listDatabasesAcrossProjects).toHaveBeenLastCalledWith(expect.objectContaining({ pageToken: "t2" }));
  });

  it("shows an empty state", async () => {
    renderFeature({ listDatabasesAcrossProjects: vi.fn().mockResolvedValue({ databases: [], nextPageToken: "" }) });

    expect(await screen.findByText(/no databases/i)).toBeTruthy();
  });

  it("surfaces a retryable list failure instead of an empty table", async () => {
    const list = vi
      .fn()
      .mockRejectedValueOnce(new Error("cluster west unreachable"))
      .mockResolvedValue({ databases: [summary()], nextPageToken: "" });
    renderFeature({ listDatabasesAcrossProjects: list });

    expect(await screen.findByText("Could not load databases")).toBeTruthy();
    expect(screen.queryByText(/no databases/i)).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("main")).toBeTruthy();
  });

  it("force-stops a database only after a confirmation that names it and records a reason", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    await screen.findByText("main");

    await user.click(screen.getByRole("button", { name: "Force stop main" }));
    expect(api.forceStopDatabase).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("dialog", { name: /force stop main/i });
    await user.type(within(dialog).getByLabelText("Reason"), "  abuse report #42 ");
    await user.click(within(dialog).getByRole("button", { name: "Confirm force stop" }));

    await waitFor(() =>
      expect(api.forceStopDatabase).toHaveBeenCalledWith({
        projectId: "p-1",
        environmentId: "e-1",
        databaseId: "db-1",
        reason: "abuse report #42",
      }),
    );
    expect(await screen.findByText("Force-stopped main")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("does not allow confirming a force stop without a reason", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    await screen.findByText("main");

    await user.click(screen.getByRole("button", { name: "Force stop main" }));
    const confirm = (await screen.findByRole("button", { name: "Confirm force stop" })) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.type(screen.getByLabelText("Reason"), "   ");
    expect(confirm.disabled).toBe(true);
    expect(api.forceStopDatabase).not.toHaveBeenCalled();
  });

  it("can cancel a force stop", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    await screen.findByText("main");

    await user.click(screen.getByRole("button", { name: "Force stop main" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cancel" }));

    await waitFor(() => expect(screen.queryByRole("button", { name: "Confirm force stop" })).toBeNull());
    expect(api.forceStopDatabase).not.toHaveBeenCalled();
  });

  it("does not offer to stop a database that is already stopped", async () => {
    renderFeature({
      listDatabasesAcrossProjects: vi.fn().mockResolvedValue({
        databases: [summary({ suspended: true, phase: ResourcePhase.STOPPED })],
        nextPageToken: "",
      }),
    });
    await screen.findByText("main");

    expect(screen.queryByRole("button", { name: "Force stop main" })).toBeNull();
    expect(screen.getByText("Stopped")).toBeTruthy();
  });

  it("flags high-availability databases", async () => {
    renderFeature({
      listDatabasesAcrossProjects: vi
        .fn()
        .mockResolvedValue({ databases: [summary({ highAvailability: true })], nextPageToken: "" }),
    });

    expect(await screen.findByText("HA")).toBeTruthy();
  });

  it("shows the error when a force stop fails", async () => {
    const user = userEvent.setup();
    renderFeature({ forceStopDatabase: vi.fn().mockRejectedValue(new Error("permission denied")) });
    await screen.findByText("main");

    await user.click(screen.getByRole("button", { name: "Force stop main" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("Reason"), "capacity");
    await user.click(within(dialog).getByRole("button", { name: "Confirm force stop" }));

    expect(await within(dialog).findByText(/permission denied/i)).toBeTruthy();
  });
});
