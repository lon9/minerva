import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, ProjectState } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentOrganizationProvider } from "../../lib/current-organization-context";
import { renderFeature } from "../../test/render-feature";
import { ProjectList } from "./project-list";

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    projectAdmin: {
      listProjects: vi.fn().mockResolvedValue({ projects: [] }),
      createProject: vi.fn(),
      updateProject: vi.fn().mockResolvedValue({}),
      deleteProject: vi.fn(),
      undeleteProject: vi.fn(),
      listEnvironments: vi.fn().mockResolvedValue({ environments: [] }),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderProjects(apiClients: ApiClients, organizationId = "org-1") {
  return renderFeature(
    <CurrentOrganizationProvider organizationId={organizationId}>
      <Routes>
        <Route path="/o/:org/*" element={<ProjectList apiClients={apiClients} />} />
      </Routes>
    </CurrentOrganizationProvider>,
    { route: "/o/acme-o1/page" },
  );
}

const ACTIVE = { projectId: "project-1", name: "demo-project", state: ProjectState.ACTIVE, etag: "project-etag" };
const PENDING_DELETE = { projectId: "project-1", name: "demo-project", state: ProjectState.DELETE_REQUESTED };
const INTERNAL_ID = "00000000-0000-0000-0000-000000000000";

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getAllByRole("button", { name: "Create project" })[0]);
  return screen.findByRole("dialog");
}

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

async function openRowMenu(user: ReturnType<typeof userEvent.setup>): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
}

async function openDeleteDialog(user: ReturnType<typeof userEvent.setup>) {
  await chooseRowAction(user, "Delete");
  return screen.findByRole("alertdialog");
}

describe("ProjectList", () => {
  it("fetches and renders the projects of the current organization", async () => {
    const apiClients = createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }) });

    renderProjects(apiClients);

    expect(await screen.findByText("demo-project")).toBeTruthy();
    expect(apiClients.projectAdmin.listProjects).toHaveBeenCalledWith({ organizationId: "org-1" });
  });

  it("summarizes how many projects are active and pending deletion", async () => {
    const projects = [
      ACTIVE,
      { projectId: "project-2", name: "other", state: ProjectState.ACTIVE },
      { projectId: "project-3", name: "old", state: ProjectState.DELETE_REQUESTED },
    ];
    renderProjects(createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects }) }));

    const summary = await screen.findByRole("status", { name: "Project summary" });

    expect(within(summary).getByText("2 active")).toBeTruthy();
    expect(within(summary).getByText("1 pending deletion")).toBeTruthy();
  });

  it("shows the environment count of each active project", async () => {
    const listEnvironments = vi
      .fn()
      .mockResolvedValue({ environments: [{ environmentId: "e1" }, { environmentId: "e2" }] });
    renderProjects(
      createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }), listEnvironments }),
    );

    expect(await screen.findByText("2 environments")).toBeTruthy();
    expect(listEnvironments).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("falls back to a dash when the environment count cannot be loaded", async () => {
    renderProjects(
      createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }),
        listEnvironments: vi.fn().mockRejectedValue(new ConnectError("boom", Code.Unavailable)),
      }),
    );

    expect(await screen.findByLabelText("Environments unavailable")).toBeTruthy();
  });

  it("shows an empty state when there are no projects", async () => {
    renderProjects(createMockApiClients());

    expect(await screen.findByText("No projects yet")).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const listProjects = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ projects: [ACTIVE] });
    const user = userEvent.setup();
    renderProjects(createMockApiClients({ listProjects }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("demo-project")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const apiClients = createMockApiClients({
      listProjects: vi.fn().mockResolvedValue({
        projects: [ACTIVE, { projectId: "project-2", name: "other", state: ProjectState.ACTIVE }],
      }),
    });
    const user = userEvent.setup();
    renderProjects(apiClients);

    await user.type(await screen.findByRole("searchbox", { name: "Filter projects" }), "demo");

    expect(screen.queryByText("other")).toBeNull();
    expect(screen.getByText("demo-project")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain("q=demo");
  });

  describe("create", () => {
    it("creates a project with the entered name under the current organization, then closes and toasts", async () => {
      const createProject = vi.fn().mockResolvedValue({ projectId: "project-1", name: "new-project" });
      const apiClients = createMockApiClients({ createProject });
      const user = userEvent.setup();
      renderProjects(apiClients);

      await screen.findByText("No projects yet");
      const dialog = await openCreateDialog(user);
      await user.type(within(dialog).getByLabelText("Project name"), "new-project");
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() => {
        expect(createProject).toHaveBeenCalledWith({ name: "new-project", organizationId: "org-1" });
      });
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(await screen.findByText("Project created")).toBeTruthy();
      await waitFor(() => expect(apiClients.projectAdmin.listProjects).toHaveBeenCalledTimes(2));
    });

    it("disables Create while the name is empty", async () => {
      const user = userEvent.setup();
      renderProjects(createMockApiClients());

      await screen.findByText("No projects yet");
      const dialog = await openCreateDialog(user);

      expect((within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
    });

    it("shows the server error inside the dialog when create fails", async () => {
      const createProject = vi.fn().mockRejectedValue(new Error("name already exists"));
      const user = userEvent.setup();
      renderProjects(createMockApiClients({ createProject }));

      await screen.findByText("No projects yet");
      const dialog = await openCreateDialog(user);
      await user.type(within(dialog).getByLabelText("Project name"), "dup");
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      expect(await within(dialog).findByText("name already exists")).toBeTruthy();
    });

    it("shows a friendly message instead of the raw server error when permission is denied", async () => {
      const createProject = vi
        .fn()
        .mockRejectedValue(new ConnectError("principal lacks project.create", Code.PermissionDenied));
      const user = userEvent.setup();
      renderProjects(createMockApiClients({ createProject }));

      await screen.findByText("No projects yet");
      const dialog = await openCreateDialog(user);
      await user.type(within(dialog).getByLabelText("Project name"), "dup");
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      expect(await within(dialog).findByText(/don't have permission/i)).toBeTruthy();
      // A failed submit is about the whole form, not the name field.
      expect(dialog.querySelector('[aria-invalid="true"]')).toBeNull();
      expect(screen.queryByText(/principal lacks/i)).toBeNull();
    });
  });

  describe("deletion", () => {
    it("requires re-typing the project id before the delete can be confirmed", async () => {
      const apiClients = createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }) });
      const user = userEvent.setup();
      renderProjects(apiClients);

      const dialog = await openDeleteDialog(user);
      const confirm = within(dialog).getByRole("button", { name: "Delete project" }) as HTMLButtonElement;
      expect(confirm.disabled).toBe(true);

      await user.type(within(dialog).getByLabelText("Type the project name (demo-project) to confirm"), "wrong-name");
      expect(confirm.disabled).toBe(true);

      await user.clear(within(dialog).getByLabelText("Type the project name (demo-project) to confirm"));
      await user.type(within(dialog).getByLabelText("Type the project name (demo-project) to confirm"), "demo-project");
      expect(confirm.disabled).toBe(false);
    });

    it("explains the grace period before deleting", async () => {
      const apiClients = createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }) });
      const user = userEvent.setup();
      renderProjects(apiClients);

      const dialog = await openDeleteDialog(user);

      expect(within(dialog).getByText(/grace period/i)).toBeTruthy();
    });

    it("deletes the project, refreshes the list and toasts after confirmation", async () => {
      const deleteProject = vi.fn().mockResolvedValue({});
      const apiClients = createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }),
        deleteProject,
      });
      const user = userEvent.setup();
      renderProjects(apiClients);

      const dialog = await openDeleteDialog(user);
      await user.type(within(dialog).getByLabelText(/Type the project name/), "demo-project");
      await user.click(within(dialog).getByRole("button", { name: "Delete project" }));

      await waitFor(() => expect(deleteProject).toHaveBeenCalledWith({ projectId: "project-1" }));
      await waitFor(() => expect(apiClients.projectAdmin.listProjects).toHaveBeenCalledTimes(2));
      expect(await screen.findByText("Project scheduled for deletion")).toBeTruthy();
      expect(screen.queryByRole("alertdialog")).toBeNull();
    });

    it("does not call the API when the confirmation is cancelled", async () => {
      const apiClients = createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }) });
      const user = userEvent.setup();
      renderProjects(apiClients);

      const dialog = await openDeleteDialog(user);
      await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

      expect(screen.queryByRole("alertdialog")).toBeNull();
      expect(apiClients.projectAdmin.deleteProject).not.toHaveBeenCalled();
    });

    it("shows a friendly message when delete is permission denied", async () => {
      const deleteProject = vi
        .fn()
        .mockRejectedValue(new ConnectError("lacks project.projects.delete", Code.PermissionDenied));
      const apiClients = createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }),
        deleteProject,
      });
      const user = userEvent.setup();
      renderProjects(apiClients);

      const dialog = await openDeleteDialog(user);
      await user.type(within(dialog).getByLabelText(/Type the project name/), "demo-project");
      await user.click(within(dialog).getByRole("button", { name: "Delete project" }));

      expect(await screen.findByText(/don't have permission/i)).toBeTruthy();
      expect(screen.queryByText(/lacks project/i)).toBeNull();
    });

    it("shows a pending-deletion badge and a restore button for DELETE_REQUESTED projects", async () => {
      const apiClients = createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({ projects: [PENDING_DELETE] }),
      });
      renderProjects(apiClients);

      expect(await screen.findByText("Pending deletion")).toBeTruthy();
      await openRowMenu(userEvent.setup());
      expect(await screen.findByRole("menuitem", { name: "Restore" })).toBeTruthy();
      expect(screen.queryByRole("menuitem", { name: "Delete" })).toBeNull();
    });

    it("restores a DELETE_REQUESTED project, refreshes the list and toasts", async () => {
      const undeleteProject = vi.fn().mockResolvedValue({});
      const apiClients = createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({ projects: [PENDING_DELETE] }),
        undeleteProject,
      });
      const user = userEvent.setup();
      renderProjects(apiClients);

      await chooseRowAction(user, "Restore");

      await waitFor(() => expect(undeleteProject).toHaveBeenCalledWith({ projectId: "project-1" }));
      await waitFor(() => expect(apiClients.projectAdmin.listProjects).toHaveBeenCalledTimes(2));
      expect(await screen.findByText("Project restored")).toBeTruthy();
    });

    it("shows a friendly message when restore is permission denied", async () => {
      const undeleteProject = vi
        .fn()
        .mockRejectedValue(new ConnectError("lacks project.projects.delete", Code.PermissionDenied));
      const apiClients = createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({ projects: [PENDING_DELETE] }),
        undeleteProject,
      });
      const user = userEvent.setup();
      renderProjects(apiClients);

      await chooseRowAction(user, "Restore");

      expect(await screen.findByText(/don't have permission/i)).toBeTruthy();
      expect(screen.queryByText(/lacks project/i)).toBeNull();
    });

    it.each([
      [ProjectState.DELETING, "Deleting"],
      [ProjectState.DELETED, "Deleted"],
    ])("offers no actions for a project in state %s", async (state, badge) => {
      const apiClients = createMockApiClients({
        listProjects: vi
          .fn()
          .mockResolvedValue({ projects: [{ projectId: "project-1", name: "demo-project", state }] }),
      });
      renderProjects(apiClients);

      expect(await screen.findByText(badge)).toBeTruthy();
      expect(screen.queryByRole("button", { name: /^Actions for / })).toBeNull();
      expect(screen.queryByRole("link", { name: "demo-project" })).toBeNull();
    });

    it("shows the date until which a DELETE_REQUESTED project can be restored", async () => {
      const apiClients = createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({
          projects: [
            { ...PENDING_DELETE, gracePeriodExpireTime: { seconds: BigInt(Date.UTC(2026, 9, 1) / 1000), nanos: 0 } },
          ],
        }),
      });
      renderProjects(apiClients);

      expect(await screen.findByText(/restorable until Oct 1, 2026/i)).toBeTruthy();
    });

    it("offers no delete button for the internal project", async () => {
      const apiClients = createMockApiClients({
        listProjects: vi.fn().mockResolvedValue({
          projects: [{ projectId: INTERNAL_ID, name: "internal", state: ProjectState.ACTIVE }],
        }),
      });
      renderProjects(apiClients);

      expect(await screen.findByRole("link", { name: "internal" })).toBeTruthy();
      await openRowMenu(userEvent.setup());
      expect(await screen.findByRole("menuitem", { name: "Rename" })).toBeTruthy();
      expect(screen.queryByRole("menuitem", { name: "Delete" })).toBeNull();
    });
  });

  it("links an active project to its dashboard, named for readability", async () => {
    const projectId = "22222222-2222-4222-8222-222222222222";
    const apiClients = createMockApiClients({
      listProjects: vi.fn().mockResolvedValue({
        projects: [{ projectId: projectId, name: "demo-project", state: ProjectState.ACTIVE }],
      }),
    });
    renderProjects(apiClients);

    await screen.findByText("demo-project");
    expect(screen.getByRole("link", { name: "demo-project" }).getAttribute("href")).toBe(
      `/o/acme-o1/p/demo-project-${projectId}`,
    );
  });

  it("does not link the name of a project that is pending deletion", async () => {
    const apiClients = createMockApiClients({
      listProjects: vi.fn().mockResolvedValue({ projects: [PENDING_DELETE] }),
    });
    renderProjects(apiClients);

    await screen.findByText("demo-project");
    expect(screen.queryByRole("link", { name: "demo-project" })).toBeNull();
  });
});

describe("ProjectList rename", () => {
  async function openRenameDialog(user: ReturnType<typeof userEvent.setup>) {
    await chooseRowAction(user, "Rename");
    return screen.findByRole("dialog");
  }

  it("renames the project, then closes, toasts and refetches the list", async () => {
    const listProjects = vi.fn().mockResolvedValue({ projects: [ACTIVE] });
    const apiClients = createMockApiClients({ listProjects });
    const user = userEvent.setup();
    renderProjects(apiClients);

    const dialog = await openRenameDialog(user);
    const input = within(dialog).getByLabelText("Project name") as HTMLInputElement;
    expect(input.value).toBe("demo-project");
    await user.clear(input);
    await user.type(input, "renamed");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(apiClients.projectAdmin.updateProject).toHaveBeenCalledWith({
        projectId: "project-1",
        resource: { name: "renamed", etag: "project-etag" },
        updateMask: { paths: ["name"] },
      }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("Project renamed")).toBeTruthy();
    await waitFor(() => expect(listProjects).toHaveBeenCalledTimes(2));
  });

  it("does not offer Rename for a project pending deletion", async () => {
    renderProjects(createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [PENDING_DELETE] }) }));

    await screen.findByText("demo-project");

    expect(screen.queryByRole("button", { name: /^Actions for / })).not.toBeNull();
    await openRowMenu(userEvent.setup());
    expect(screen.queryByRole("menuitem", { name: "Rename" })).toBeNull();
  });

  it("disables Save while the name is empty or unchanged", async () => {
    const user = userEvent.setup();
    renderProjects(createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }) }));

    const dialog = await openRenameDialog(user);
    const save = within(dialog).getByRole("button", { name: "Save" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);

    await user.clear(within(dialog).getByLabelText("Project name"));
    expect(save.disabled).toBe(true);
  });

  it("shows the server error inside the dialog when the rename fails", async () => {
    const updateProject = vi.fn().mockRejectedValue(new ConnectError("project is not active", Code.FailedPrecondition));
    const user = userEvent.setup();
    renderProjects(
      createMockApiClients({ listProjects: vi.fn().mockResolvedValue({ projects: [ACTIVE] }), updateProject }),
    );

    const dialog = await openRenameDialog(user);
    const input = within(dialog).getByLabelText("Project name");
    await user.clear(input);
    await user.type(input, "renamed");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText(/project is not active/)).toBeTruthy();
  });
});
