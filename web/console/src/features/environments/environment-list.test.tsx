import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { EnvironmentList } from "./environment-list";

const ENV_ID = "33333333-3333-4333-8333-333333333333";
const ENVIRONMENTS = [
  {
    environmentId: ENV_ID,
    projectId: "project-1",
    name: "production",
    etag: "etag-1",
    status: { phase: ResourcePhase.AVAILABLE, reason: "Bootstrapped", message: "" },
  },
  {
    id: "env-2",
    projectId: "project-1",
    name: "staging",
    status: { phase: ResourcePhase.FAILED, reason: "IsolationMissing", message: "no policy" },
  },
];

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    projectAdmin: {
      listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }),
      createEnvironment: vi.fn().mockResolvedValue({ id: "env-3" }),
      updateEnvironment: vi.fn().mockResolvedValue({}),
      deleteEnvironment: vi.fn().mockResolvedValue({}),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderEnvironments(apiClients: ApiClients) {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1">
      <Routes>
        <Route path="/o/:org/p/:project/*" element={<EnvironmentList apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route: "/o/acme-o1/p/web-p1/environments" },
  );
}

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "Create environment" }));
  return screen.findByRole("dialog");
}

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

async function openDeleteDialog(user: ReturnType<typeof userEvent.setup>) {
  await chooseRowAction(user, "Delete");
  return screen.findByRole("alertdialog");
}

describe("EnvironmentList", () => {
  it("shows why an environment is not usable instead of leaving it unmarked", async () => {
    renderEnvironments(createMockApiClients());

    const staging = (await screen.findByText("staging")).closest("tr") as HTMLElement;
    expect(within(staging).getByText("Failed")).toBeTruthy();
    expect(within(staging).getByText("IsolationMissing: no policy")).toBeTruthy();
    const production = screen.getByText("production").closest("tr") as HTMLElement;
    expect(within(production).getByText("Ready")).toBeTruthy();
  });

  it("lists the environments of the current project", async () => {
    const apiClients = createMockApiClients();

    renderEnvironments(apiClients);

    expect(await screen.findByText("production")).toBeTruthy();
    expect(screen.getByText("staging")).toBeTruthy();
    expect(apiClients.projectAdmin.listEnvironments).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("shows an empty state when the project has no environments", async () => {
    renderEnvironments(createMockApiClients({ listEnvironments: vi.fn().mockResolvedValue({ environments: [] }) }));

    expect(await screen.findByText("No environments yet")).toBeTruthy();
    // The header's button and the one in the empty state.
    expect(screen.getAllByRole("button", { name: "Create environment" })).toHaveLength(2);
  });

  it("offers a retry when the list fails to load", async () => {
    const listEnvironments = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ environments: ENVIRONMENTS });
    const user = userEvent.setup();
    renderEnvironments(createMockApiClients({ listEnvironments }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("production")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const user = userEvent.setup();
    renderEnvironments(createMockApiClients());

    await user.type(await screen.findByRole("searchbox", { name: "Filter environments" }), "stag");

    expect(screen.queryByText("production")).toBeNull();
    expect(screen.getByText("staging")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain("q=stag");
  });

  it("links each environment to its Applications page, named for readability", async () => {
    renderEnvironments(createMockApiClients());

    const links = await screen.findAllByRole("link", { name: "production" });

    expect(links[0].getAttribute("href")).toBe(`/o/acme-o1/p/web-p1/e/production-${ENV_ID}/applications`);
  });

  describe("create", () => {
    it("creates an environment in the current project, then closes and toasts", async () => {
      const apiClients = createMockApiClients();
      const user = userEvent.setup();
      renderEnvironments(apiClients);

      await screen.findByText("production");
      const dialog = await openCreateDialog(user);
      await user.type(within(dialog).getByLabelText("Environment name"), "dev");
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() =>
        expect(apiClients.projectAdmin.createEnvironment).toHaveBeenCalledWith({ projectId: "project-1", name: "dev" }),
      );
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(await screen.findByText("Environment created")).toBeTruthy();
      await waitFor(() => expect(apiClients.projectAdmin.listEnvironments).toHaveBeenCalledTimes(2));
    });

    it("disables Create while the name is empty", async () => {
      const user = userEvent.setup();
      renderEnvironments(createMockApiClients());

      await screen.findByText("production");
      const dialog = await openCreateDialog(user);

      expect((within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
    });

    it("shows the server error inside the dialog when create fails", async () => {
      const createEnvironment = vi.fn().mockRejectedValue(new Error("name already exists"));
      const user = userEvent.setup();
      renderEnvironments(createMockApiClients({ createEnvironment }));

      await screen.findByText("production");
      const dialog = await openCreateDialog(user);
      await user.type(within(dialog).getByLabelText("Environment name"), "dev");
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      expect(await within(dialog).findByText(/name already exists/)).toBeTruthy();
    });
  });

  describe("delete", () => {
    it("shows what the environment holds, and that protected databases block the deletion", async () => {
      const apiClients = createMockApiClients();
      Object.assign(apiClients, {
        applicationAdmin: {
          listApplications: vi.fn().mockResolvedValue({ applications: [{ id: "a1" }, { id: "a2" }] }),
        },
        functionAdmin: { listFunctions: vi.fn().mockResolvedValue({ functions: [{ id: "f1" }] }) },
        databaseAdmin: {
          listDatabases: vi
            .fn()
            .mockResolvedValue({ databases: [{ id: "d1", deletionProtection: true }, { id: "d2" }] }),
        },
      });
      const user = userEvent.setup();
      renderEnvironments(apiClients);

      const dialog = await openDeleteDialog(user);

      expect(await within(dialog).findByText(/2 applications, 1 function, 2 databases/)).toBeTruthy();
      expect(within(dialog).getByText(/1 database has deletion protection/)).toBeTruthy();
      expect(apiClients.applicationAdmin.listApplications).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: ENV_ID,
      });
    });

    it("says the environment is empty when nothing is in it", async () => {
      const apiClients = createMockApiClients();
      Object.assign(apiClients, {
        applicationAdmin: { listApplications: vi.fn().mockResolvedValue({ applications: [] }) },
        functionAdmin: { listFunctions: vi.fn().mockResolvedValue({ functions: [] }) },
        databaseAdmin: { listDatabases: vi.fn().mockResolvedValue({ databases: [] }) },
      });
      const user = userEvent.setup();
      renderEnvironments(apiClients);

      const dialog = await openDeleteDialog(user);

      expect(await within(dialog).findByText(/nothing in this environment/i)).toBeTruthy();
    });

    it("requires typing the environment ID before deleting", async () => {
      const apiClients = createMockApiClients();
      const user = userEvent.setup();
      renderEnvironments(apiClients);

      const dialog = await openDeleteDialog(user);
      const confirm = within(dialog).getByRole("button", { name: "Delete environment" }) as HTMLButtonElement;
      expect(confirm.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText("Type the environment name (production) to confirm"), "production");
      expect(confirm.disabled).toBe(false);
      await user.click(confirm);

      await waitFor(() =>
        expect(apiClients.projectAdmin.deleteEnvironment).toHaveBeenCalledWith({
          projectId: "project-1",
          environmentId: ENV_ID,
        }),
      );
      expect(await screen.findByText("Environment deleted")).toBeTruthy();
    });

    it("toasts the server's error message when deletion fails", async () => {
      const deleteEnvironment = vi.fn().mockRejectedValue(new Error("environment has applications"));
      const user = userEvent.setup();
      renderEnvironments(createMockApiClients({ deleteEnvironment }));

      const dialog = await openDeleteDialog(user);
      await user.type(within(dialog).getByLabelText(/Type the environment name/), "production");
      await user.click(within(dialog).getByRole("button", { name: "Delete environment" }));

      expect(await screen.findByText(/environment has applications/)).toBeTruthy();
    });
  });
});

describe("EnvironmentList rename", () => {
  async function openRenameDialog(user: ReturnType<typeof userEvent.setup>) {
    await chooseRowAction(user, "Rename");
    return screen.findByRole("dialog");
  }

  it("opens a dialog prefilled with the current name", async () => {
    const user = userEvent.setup();
    renderEnvironments(createMockApiClients());

    const dialog = await openRenameDialog(user);

    expect((within(dialog).getByLabelText("Environment name") as HTMLInputElement).value).toBe("production");
  });

  it("renames the environment in the current project, then closes and toasts", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderEnvironments(apiClients);

    const dialog = await openRenameDialog(user);
    const input = within(dialog).getByLabelText("Environment name");
    await user.clear(input);
    await user.type(input, "prod");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(apiClients.projectAdmin.updateEnvironment).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: ENV_ID,
        resource: { name: "prod", etag: "etag-1" },
        updateMask: { paths: ["name"] },
      }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("Environment renamed")).toBeTruthy();
    await waitFor(() => expect(apiClients.projectAdmin.listEnvironments).toHaveBeenCalledTimes(2));
  });

  it("disables Save while the name is empty or unchanged", async () => {
    const user = userEvent.setup();
    renderEnvironments(createMockApiClients());

    const dialog = await openRenameDialog(user);
    const save = within(dialog).getByRole("button", { name: "Save" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);

    await user.clear(within(dialog).getByLabelText("Environment name"));
    expect(save.disabled).toBe(true);
  });

  it("shows the server error inside the dialog when the rename fails", async () => {
    const updateEnvironment = vi.fn().mockRejectedValue(new Error("name already exists"));
    const user = userEvent.setup();
    renderEnvironments(createMockApiClients({ updateEnvironment }));

    const dialog = await openRenameDialog(user);
    const input = within(dialog).getByLabelText("Environment name");
    await user.clear(input);
    await user.type(input, "staging");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText(/name already exists/)).toBeTruthy();
  });

  it("shows when each environment was created, and sorts by it", async () => {
    const user = userEvent.setup();
    const older = { ...ENVIRONMENTS[0], name: "alpha", createTime: { seconds: 1_700_000_000n, nanos: 0 } };
    const newer = { ...ENVIRONMENTS[1], name: "beta", createTime: { seconds: 1_800_000_000n, nanos: 0 } };
    renderEnvironments(
      createMockApiClients({ listEnvironments: vi.fn().mockResolvedValue({ environments: [older, newer] }) }),
    );

    const header = await screen.findByRole("columnheader", { name: /Created/ });
    await user.click(within(header).getByRole("button"));
    await user.click(within(header).getByRole("button"));

    const rows = screen.getAllByRole("row").slice(1);
    expect(rows[0].textContent).toContain("beta");
    expect(rows[1].textContent).toContain("alpha");
  });
});
