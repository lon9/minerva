import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { TaskDetail } from "./task-detail";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));

const TASK_ID = "11111111-1111-4111-8111-111111111111";
const OPEN = { phase: ResourcePhase.AVAILABLE, reason: "Active", message: "" };
const READY = { phase: ResourcePhase.AVAILABLE, reason: "Ready", message: "" };

const TASK = {
  taskId: TASK_ID,
  projectId: "project-1",
  parentTaskId: "",
  description: "try a sample",
  createdBy: "user-1",
  clientId: "client-1",
  status: OPEN,
};

type Methods = Record<string, Record<string, unknown>>;

function listOf(field: string, items: unknown[]) {
  return vi.fn().mockResolvedValue({ [field]: items, nextPageToken: "" });
}

function createMockApiClients(overrides: Methods = {}): ApiClients {
  const clients: Methods = {
    projectAdmin: {
      getTask: vi.fn().mockResolvedValue(TASK),
      listTasks: listOf("tasks", [
        TASK,
        { taskId: "child-1", parentTaskId: TASK_ID, description: "child work", status: OPEN },
        { taskId: "other-1", parentTaskId: "", description: "unrelated work", status: OPEN },
      ]),
      listEnabledServices: vi.fn().mockResolvedValue({
        enabledServices: [
          "application",
          "function",
          "database",
          "kv",
          "workspace",
          "storage",
          "secret",
          "pubsub",
          "routing",
        ].map((serviceName) => ({ serviceName })),
      }),
      listEnvironments: listOf("environments", [
        { environmentId: "env-1", name: "task-env", taskId: TASK_ID, status: READY },
        { environmentId: "env-2", name: "production", taskId: "", status: READY },
      ]),
      closeTask: vi.fn().mockResolvedValue({}),
      extendTask: vi.fn().mockResolvedValue({}),
    },
    applicationAdmin: {
      listApplications: listOf("applications", [{ applicationId: "a1", name: "web", status: READY }]),
    },
    jobAdmin: { listJobs: listOf("jobs", []) },
    functionAdmin: { listFunctions: listOf("functions", []) },
    databaseAdmin: { listDatabases: listOf("databases", []) },
    kvAdmin: { listKVStores: listOf("kvStores", []) },
    workspaceAdmin: { listWorkspaces: listOf("workspaces", []) },
    storageAdmin: {
      listBuckets: listOf("buckets", [
        { name: "scratch", taskId: TASK_ID, status: READY },
        { name: "keep-me", taskId: "", status: READY },
      ]),
    },
    secretAdmin: { listSecrets: listOf("secrets", []) },
    pubsub: { listTopics: listOf("topics", []), listSubscriptions: listOf("subscriptions", []) },
    routing: { listCustomDomains: listOf("customDomains", []) },
    iamAdmin: {
      listMcpClients: vi.fn().mockResolvedValue({ mcpClients: [{ clientId: "client-1", name: "Claude Code" }] }),
      deleteMcpClient: vi.fn().mockResolvedValue({}),
    },
  };
  for (const [service, methods] of Object.entries(overrides)) {
    clients[service] = { ...clients[service], ...methods };
  }
  return clients as unknown as ApiClients;
}

function renderDetail(apiClients: ApiClients) {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1">
      <TaskDetail apiClients={apiClients} taskId={TASK_ID} />
    </CurrentProjectProvider>,
  );
}

describe("TaskDetail", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReturnValue({ currentUser: { id: "user-1", email: "u@example.com" } } as never);
  });

  it("lists what the task owns, including what runs in its environments, and nothing else", async () => {
    const apiClients = createMockApiClients();
    renderDetail(apiClients);

    expect((await screen.findAllByText("task-env")).length).toBeGreaterThan(0);
    expect(await screen.findByText("web")).toBeTruthy();
    expect(await screen.findByText("scratch")).toBeTruthy();
    expect(await screen.findByText("child work")).toBeTruthy();
    expect(screen.queryByText("production")).toBeNull();
    expect(screen.queryByText("keep-me")).toBeNull();
    expect(screen.queryByText("unrelated work")).toBeNull();
    expect(apiClients.applicationAdmin.listApplications).toHaveBeenCalledTimes(1);
  });

  it("reads every page of a list", async () => {
    const listBuckets = vi
      .fn()
      .mockResolvedValueOnce({ buckets: [], nextPageToken: "next" })
      .mockResolvedValue({ buckets: [{ name: "page-two", taskId: TASK_ID }], nextPageToken: "" });
    renderDetail(createMockApiClients({ storageAdmin: { listBuckets } }));

    expect(await screen.findByText("page-two")).toBeTruthy();
    expect(listBuckets).toHaveBeenLastCalledWith(expect.objectContaining({ pageToken: "next" }));
  });

  it("does not ask a service that is not enabled", async () => {
    const apiClients = createMockApiClients({
      projectAdmin: { listEnabledServices: vi.fn().mockResolvedValue({ enabledServices: [] }) },
    });
    renderDetail(apiClients);

    expect(await screen.findByText("task-env")).toBeTruthy();
    expect(apiClients.storageAdmin.listBuckets).not.toHaveBeenCalled();
    expect(apiClients.routing.listCustomDomains).not.toHaveBeenCalled();
    expect(apiClients.applicationAdmin.listApplications).not.toHaveBeenCalled();
  });

  it("says which kind could not be listed and still shows the others", async () => {
    renderDetail(
      createMockApiClients({ secretAdmin: { listSecrets: vi.fn().mockRejectedValue(new Error("denied")) } }),
    );

    expect(await screen.findByText("Could not list: Secret")).toBeTruthy();
    expect(await screen.findByText("scratch")).toBeTruthy();
  });

  it("stops the viewer's own agent only after confirmation", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderDetail(apiClients);

    await user.click(await screen.findByRole("button", { name: "Stop agent" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/every task it created/i)).toBeTruthy();
    expect(apiClients.iamAdmin.deleteMcpClient).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "Stop agent" }));

    await waitFor(() => expect(apiClients.iamAdmin.deleteMcpClient).toHaveBeenCalledWith({ clientId: "client-1" }));
  });

  it("offers no stop for a task another user created, even with the same client", async () => {
    vi.mocked(useAuth).mockReturnValue({ currentUser: { id: "user-2", email: "v@example.com" } } as never);
    const apiClients = createMockApiClients();
    renderDetail(apiClients);

    await screen.findByText("scratch");
    expect(screen.queryByRole("button", { name: "Stop agent" })).toBeNull();
    expect(apiClients.iamAdmin.listMcpClients).not.toHaveBeenCalled();
  });

  it("offers no stop when the task's client is not one of the viewer's MCP clients", async () => {
    renderDetail(createMockApiClients({ iamAdmin: { listMcpClients: vi.fn().mockResolvedValue({ mcpClients: [] }) } }));

    await screen.findByText("scratch");
    expect(screen.queryByRole("button", { name: "Stop agent" })).toBeNull();
  });

  it("shows why a cleanup is blocked and lets it be retried", async () => {
    const blocked = {
      ...TASK,
      status: { phase: ResourcePhase.DELETING, reason: "DeletionBlocked", message: "database db1 is protected" },
    };
    const apiClients = createMockApiClients({ projectAdmin: { getTask: vi.fn().mockResolvedValue(blocked) } });
    const user = userEvent.setup();
    renderDetail(apiClients);

    expect(await screen.findByText("database db1 is protected")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Extend to 24 hours from now" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Retry cleanup" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Close task" }));

    await waitFor(() => expect(apiClients.projectAdmin.closeTask).toHaveBeenCalledWith({ taskId: TASK_ID }));
  });

  it("names the child tasks that closing the task will also close", async () => {
    const user = userEvent.setup();
    renderDetail(createMockApiClients());

    await user.click(await screen.findByRole("button", { name: "Close" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/1 child task will be closed with it: child work/)).toBeTruthy();
  });

  it("shows no expiry or actions for a closed task", async () => {
    const closed = { ...TASK, status: { phase: ResourcePhase.DELETED, reason: "Closed", message: "" } };
    renderDetail(createMockApiClients({ projectAdmin: { getTask: vi.fn().mockResolvedValue(closed) } }));

    expect(await screen.findByText("Closed")).toBeTruthy();
    expect(screen.queryByText("Expires")).toBeNull();
    expect(screen.queryByRole("button", { name: "Close" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Stop agent" })).toBeNull();
  });

  it("says when the task no longer exists", async () => {
    const getTask = vi.fn().mockRejectedValue(new ConnectError("no such task", Code.NotFound));
    renderDetail(createMockApiClients({ projectAdmin: { getTask } }));

    expect(await screen.findByText("Task not found")).toBeTruthy();
  });
});
