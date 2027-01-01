import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { TaskList } from "./task-list";

const TASKS = [
  {
    taskId: "11111111-1111-4111-8111-111111111111",
    projectId: "project-1",
    description: "try a sample",
    status: { phase: ResourcePhase.AVAILABLE, reason: "Active", message: "" },
  },
  {
    taskId: "22222222-2222-4222-8222-222222222222",
    projectId: "project-1",
    description: "load test",
    status: { phase: ResourcePhase.DELETING, reason: "DeletionBlocked", message: "database db1 is protected" },
  },
];

const CHILD = {
  taskId: "33333333-3333-4333-8333-333333333333",
  projectId: "project-1",
  parentTaskId: TASKS[0].taskId,
  description: "sample child",
  status: { phase: ResourcePhase.AVAILABLE, reason: "Active", message: "" },
};
const GRANDCHILD = {
  taskId: "44444444-4444-4444-8444-444444444444",
  projectId: "project-1",
  parentTaskId: CHILD.taskId,
  description: "sample grandchild",
  status: { phase: ResourcePhase.AVAILABLE, reason: "Active", message: "" },
};

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    projectAdmin: {
      listTasks: vi.fn().mockResolvedValue({ tasks: TASKS }),
      extendTask: vi.fn().mockResolvedValue({}),
      closeTask: vi.fn().mockResolvedValue({}),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderTasks(apiClients: ApiClients) {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1">
      <TaskList apiClients={apiClients} />
    </CurrentProjectProvider>,
  );
}

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, description: string, item: string) {
  const row = (await screen.findByText(description)).closest("tr") as HTMLElement;
  await user.click(within(row).getByRole("button", { name: /^Actions for / }));
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("TaskList", () => {
  it("shows why a cleanup is blocked", async () => {
    renderTasks(createMockApiClients());

    const row = (await screen.findByText("load test")).closest("tr") as HTMLElement;
    expect(within(row).getByText("Deletion blocked")).toBeTruthy();
    expect(within(row).getByText("database db1 is protected")).toBeTruthy();
  });

  it("extends an open task by 24 hours from now", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderTasks(apiClients);

    await chooseRowAction(user, "try a sample", "Extend to 24 hours from now");

    await waitFor(() =>
      expect(apiClients.projectAdmin.extendTask).toHaveBeenCalledWith({
        projectId: "project-1",
        taskId: TASKS[0].taskId,
        ttlSeconds: 86400,
      }),
    );
  });

  it("closes a task only after the deletion is confirmed", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderTasks(apiClients);

    await chooseRowAction(user, "try a sample", "Close");
    const dialog = await screen.findByRole("alertdialog");
    expect(apiClients.projectAdmin.closeTask).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "Close task" }));

    await waitFor(() => expect(apiClients.projectAdmin.closeTask).toHaveBeenCalledWith({ taskId: TASKS[0].taskId }));
  });

  it("lists each child task under its parent, indented by depth", async () => {
    // Arrange: the server returns the child before its parent.
    const apiClients = createMockApiClients({
      listTasks: vi.fn().mockResolvedValue({ tasks: [GRANDCHILD, CHILD, ...TASKS] }),
    });

    // Act
    renderTasks(apiClients);
    await screen.findByText("sample grandchild");

    // Assert
    const names = screen.getAllByRole("row").map((row) => within(row).queryByTestId("task-name")?.textContent);
    expect(names.filter(Boolean)).toEqual(["try a sample", "sample child", "sample grandchild", "load test"]);
    const depthOf = (name: string) => screen.getByText(name).closest("[data-depth]")?.getAttribute("data-depth");
    expect(depthOf("try a sample")).toBe("0");
    expect(depthOf("sample child")).toBe("1");
    expect(depthOf("sample grandchild")).toBe("2");
  });

  it("names the child tasks that closing a task will also close", async () => {
    const apiClients = createMockApiClients({
      listTasks: vi.fn().mockResolvedValue({ tasks: [...TASKS, CHILD, GRANDCHILD] }),
    });
    const user = userEvent.setup();
    renderTasks(apiClients);

    await chooseRowAction(user, "try a sample", "Close");

    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByText(/2 child tasks will be closed with it: sample child, sample grandchild/),
    ).toBeTruthy();
  });

  it("says nothing about child tasks when the task has none", async () => {
    const user = userEvent.setup();
    renderTasks(createMockApiClients());

    await chooseRowAction(user, "load test", "Close");

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).queryByText(/child tasks? will be closed/)).toBeNull();
  });
});
